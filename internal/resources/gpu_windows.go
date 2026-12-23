package resources

import (
	"runtime"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// GPU Engine reports one counter per process and engine. Sum users of
// the same physical engine and report the busiest engine across adapters.
func gpuSampler() (func() int, func()) {
	fallback := func() int { return 0 }
	dll := windows.NewLazySystemDLL("pdh.dll")
	open := dll.NewProc("PdhOpenQueryW")
	add := dll.NewProc("PdhAddEnglishCounterW")
	collect := dll.NewProc("PdhCollectQueryData")
	array := dll.NewProc("PdhGetFormattedCounterArrayW")
	closeQuery := dll.NewProc("PdhCloseQuery")
	for _, p := range []*windows.LazyProc{open, add, collect, array, closeQuery} {
		if p.Find() != nil {
			return fallback, func() {}
		}
	}
	var query, counter uintptr
	if status, _, _ := open.Call(0, 0, uintptr(unsafe.Pointer(&query))); status != 0 {
		return fallback, func() {}
	}
	cleanup := func() { closeQuery.Call(query) }
	path, _ := windows.UTF16PtrFromString(`\GPU Engine(*)\Utilization Percentage`)
	if status, _, _ := add.Call(query, uintptr(unsafe.Pointer(path)), 0, uintptr(unsafe.Pointer(&counter))); status != 0 {
		return fallback, cleanup
	}
	type item struct {
		Name     *uint16
		Padding  [8 - unsafe.Sizeof(uintptr(0))]byte
		Status   uint32
		Reserved uint32
		Value    float64
	}
	var buf []uint64
	return func() int {
		if status, _, _ := collect.Call(query); status != 0 {
			return 0
		}
		var size, count uint32
		read := func(dst uintptr) uint32 {
			result, _, _ := array.Call(counter, 0x200, uintptr(unsafe.Pointer(&size)), uintptr(unsafe.Pointer(&count)), dst)
			return uint32(result)
		}
		if read(0) != 0x800007d2 || size == 0 || size > 16<<20 {
			return 0
		}
		if len(buf)*8 < int(size) {
			buf = make([]uint64, (size+7)/8)
		}
		size = uint32(len(buf) * 8)
		if read(uintptr(unsafe.Pointer(&buf[0]))) != 0 || uint64(count)*uint64(unsafe.Sizeof(item{})) > uint64(size) {
			return 0
		}
		sums := map[string]float64{}
		peak := 0.0
		for _, v := range unsafe.Slice((*item)(unsafe.Pointer(&buf[0])), count) {
			if v.Status > 1 || v.Value <= 0 || v.Name == nil {
				continue
			}
			_, engine, ok := strings.Cut(windows.UTF16PtrToString(v.Name), "_luid_")
			if ok {
				sums[engine] += v.Value
				peak = max(peak, sums[engine])
			}
		}
		runtime.KeepAlive(buf)
		return min(100, int(peak))
	}, cleanup
}
