package agent

import (
	"context"
	"fmt"
	"golang.org/x/sys/windows"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func TestACPProcessFixture(t *testing.T) {
	mode := os.Getenv("DZX_ACP_FIXTURE")
	if mode == "" {
		return
	}
	if mode == "leaf" {
		if err := os.WriteFile("leaf", []byte(strconv.Itoa(os.Getpid())), 0600); err != nil {
			t.Fatal(err)
		}
		time.Sleep(12 * time.Second)
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestACPProcessFixture$")
	cmd.Env = append(os.Environ(), "DZX_ACP_FIXTURE=leaf")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if mode == "exit" {
		for i := 0; i < 200; i++ {
			if _, err := os.Stat("finish"); err == nil {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	time.Sleep(10 * time.Second)
}

func TestACPProcessTree(t *testing.T) {
	for _, mode := range []string{"exit", "cancel", "close"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			client, err := SpawnACP(ctx, os.Args[0], []string{"-test.run=^TestACPProcessFixture$"}, dir, append(os.Environ(), "DZX_ACP_FIXTURE="+mode), nil, nil, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			var pid int
			for i := 0; i < 250; i++ {
				b, _ := os.ReadFile(filepath.Join(dir, "leaf"))
				if _, err := fmt.Sscanf(string(b), "%d", &pid); err == nil && pid > 0 {
					break
				}
				time.Sleep(20 * time.Millisecond)
			}
			if pid <= 0 {
				t.Fatal("fixture did not start")
			}
			h, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_TERMINATE, false, uint32(pid))
			if err != nil {
				t.Fatal(err)
			}
			defer windows.CloseHandle(h)
			switch mode {
			case "exit":
				if err = os.WriteFile(filepath.Join(dir, "finish"), nil, 0600); err != nil {
					t.Fatal(err)
				}
			case "cancel":
				cancel()
			case "close":
				if err = client.Close(); err != nil {
					t.Fatal(err)
				}
			}
			select {
			case <-client.doneCh:
			case <-time.After(6 * time.Second):
				t.Fatal("process did not exit")
			}
			if status, err := windows.WaitForSingleObject(h, 2000); err != nil || status != windows.WAIT_OBJECT_0 {
				_ = windows.TerminateProcess(h, 1)
				t.Fatalf("fixture child still running: %v %v", status, err)
			}
		})
	}
}
