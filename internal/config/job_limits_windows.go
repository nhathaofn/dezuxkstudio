package config

import (
	"os"
	"strconv"
)

// JobLimits apply to each external process tree. A memory cap is opt-in:
// denying commit to an encoder can abort an export.
func JobLimits() (uint32, uintptr) {
	cpu, err := strconv.Atoi(os.Getenv("DZX_JOB_CPU_PERCENT"))
	if err != nil || cpu < 1 || cpu > 100 {
		cpu = 90
	}
	mib, parseErr := strconv.ParseUint(os.Getenv("DZX_JOB_MEMORY_MIB"), 10, 32)
	if parseErr != nil || mib < 512 || mib > uint64(^uintptr(0)>>20) {
		mib = 0
	}
	return uint32(cpu * 100), uintptr(mib) << 20
}
