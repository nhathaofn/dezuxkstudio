package resources

import (
	"testing"
	"time"
)

func TestWindowsSample(t *testing.T) {
	sample, closeSampler := SystemSampler()
	defer closeSampler()
	time.Sleep(300 * time.Millisecond)
	cpu, ram, gpu := sample()
	t.Logf("CPU %d%% RAM %d%% GPU %d%%", cpu, ram, gpu)
	if cpu < 0 || cpu > 100 || ram < 1 || ram > 100 || gpu < 0 || gpu > 100 {
		t.Fatal("invalid system usage")
	}
}
