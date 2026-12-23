package proc

import (
	"golang.org/x/sys/windows"
	"os"
	"os/exec"
	"testing"
	"time"
	"unsafe"
)

func TestJobLimits(t *testing.T) {
	t.Setenv("DZX_JOB_CPU_PERCENT", "75")
	t.Setenv("DZX_JOB_MEMORY_MIB", "2048")
	if c, m := jobLimits(); c != 7500 || m != 2048<<20 {
		t.Fatal(c, m)
	}
	t.Setenv("DZX_JOB_CPU_PERCENT", "101")
	t.Setenv("DZX_JOB_MEMORY_MIB", "1")
	if c, m := jobLimits(); c != 9000 || m != 0 {
		t.Fatal(c, m)
	}
}

func TestWindowsJobEnforced(t *testing.T) {
	if os.Getenv("DZX_JOB_CHILD") == "yes" {
		time.Sleep(15 * time.Second)
		return
	}
	t.Setenv("DZX_JOB_CPU_PERCENT", "80")
	t.Setenv("DZX_JOB_MEMORY_MIB", "4096")
	cmd := exec.Command(os.Args[0], "-test.run=^TestWindowsJobEnforced$")
	cmd.Env = append(os.Environ(), "DZX_JOB_CHILD=yes")
	if err := Start(cmd); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait(); Release(cmd) }()
	jobsMu.Lock()
	job := jobs[cmd]
	jobsMu.Unlock()
	if job == 0 {
		t.Skip("Windows refused nested jobs")
	}
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	if err := windows.QueryInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)), nil); err != nil {
		t.Fatal(err)
	}
	if uint64(info.JobMemoryLimit) != 4096<<20 {
		t.Fatalf("memory %d", info.JobMemoryLimit)
	}
	var rate [2]uint32
	if err := windows.QueryInformationJobObject(job, windows.JobObjectCpuRateControlInformation, uintptr(unsafe.Pointer(&rate)), uint32(unsafe.Sizeof(rate)), nil); err != nil {
		t.Skip(err)
	}
	if rate[0] == 0 {
		t.Skip("CPU control unavailable on this host")
	}
	if rate[1] != 8000 {
		t.Fatal(rate)
	}
}
