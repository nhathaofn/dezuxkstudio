package resources

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestAdmission(t *testing.T) {
	m := New(Cost{CPU: 4, MiB: 1024, GPU: 1})
	for _, c := range []Cost{{CPU: 4}, {MiB: 1024}, {GPU: 1}} {
		release, err := m.Acquire(context.Background(), c)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Millisecond)
		if _, err = m.Acquire(ctx, c); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("should wait for %+v: %v", c, err)
		}
		cancel()
		release()
		release()
		if m.Usage() != (Cost{}) {
			t.Fatal("reservation leaked")
		}
	}
}
func TestHardwareEncoder(t *testing.T) {
	c, ok := FFmpegCost("ffmpeg.exe", []string{"-c:v", "h264_nvenc"})
	if !ok || c.GPU != 1 {
		t.Fatal(c)
	}
	if _, ok := FFmpegCost("ffmpeg", []string{"-encoders"}); ok {
		t.Fatal("probe should bypass media queue")
	}
}

func TestPressureHysteresis(t *testing.T) {
	m := New(Cost{4, 100, 1})
	if !m.UpdateLoad(92, 0, 0) || !m.UpdateLoad(80, 0, 0) || m.UpdateLoad(60, 60, 10) {
		t.Fatal("CPU hysteresis")
	}
	release, _ := m.Acquire(context.Background(), Cost{CPU: 1})
	defer release()
	m.UpdateLoad(0, 90, 0)
	r := &request{cost: Cost{CPU: 1}, ready: make(chan struct{})}
	m.waiters = append(m.waiters, r)
	m.UpdateLoad(0, 0, 95)
	select {
	case <-r.ready:
		t.Fatal("admitted during pressure")
	default:
	}
	m.UpdateLoad(0, 0, 0)
	select {
	case <-r.ready:
	default:
		t.Fatal("did not resume")
	}
}

func TestCPUProgressWithBusyGPU(t *testing.T) {
	m := New(Cost{CPU: 4, MiB: 1024, GPU: 1})
	release, err := m.Acquire(t.Context(), Cost{GPU: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	finished := make(chan error, 1)
	go func() {
		done, err := m.Acquire(ctx, Cost{GPU: 1})
		if err == nil {
			done()
		}
		finished <- err
	}()
	deadline := time.Now().Add(time.Second)
	for {
		m.mu.Lock()
		queued := len(m.waiters) > 0
		m.mu.Unlock()
		if queued {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("GPU waiter missing")
		}
		time.Sleep(time.Millisecond)
	}
	cpuCtx, stop := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer stop()
	done, err := m.Acquire(cpuCtx, Cost{CPU: 1, MiB: 64})
	if err != nil {
		t.Fatal(err)
	}
	done()
	release()
	if err := <-finished; err != nil {
		t.Fatal(err)
	}
	if m.Usage() != (Cost{}) {
		t.Fatal("reservation leaked")
	}
}
