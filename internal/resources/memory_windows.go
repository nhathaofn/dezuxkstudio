package resources

import (
	"golang.org/x/sys/windows"
	"unsafe"
)

type memoryStatus struct {
	Length, Load                                                     uint32
	Total, Available, Page, FreePage, Virtual, FreeVirtual, Extended uint64
}

func readMemory() (s memoryStatus) {
	s.Length = uint32(unsafe.Sizeof(s))
	ok, _, _ := windows.NewLazySystemDLL("kernel32.dll").NewProc("GlobalMemoryStatusEx").Call(uintptr(unsafe.Pointer(&s)))
	if ok == 0 {
		return memoryStatus{}
	}
	return s
}
func memoryBudget() int {
	s := readMemory()
	if s.Total == 0 {
		return 2048
	}
	// Reserve most physical RAM for the OS, WebView2, decoders and other apps.
	return int(max(512, min(8192, s.Total>>22, s.Available>>21)))
}

func SystemSampler() (func() (int, int, int), func()) {
	times := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetSystemTimes")
	var lastIdle, lastTotal uint64
	gpu, closeGPU := gpuSampler()
	sample := func() (int, int, int) {
		var idle, kernel, user uint64
		ok, _, _ := times.Call(uintptr(unsafe.Pointer(&idle)), uintptr(unsafe.Pointer(&kernel)), uintptr(unsafe.Pointer(&user)))
		cpu := 0
		if ok != 0 {
			total := kernel + user
			if lastTotal > 0 && total > lastTotal && idle >= lastIdle && idle-lastIdle <= total-lastTotal {
				cpu = 100 - int(100*(idle-lastIdle)/(total-lastTotal))
			}
			lastIdle, lastTotal = idle, total
		}
		return cpu, int(readMemory().Load), gpu()
	}
	sample()
	return sample, closeGPU
}
