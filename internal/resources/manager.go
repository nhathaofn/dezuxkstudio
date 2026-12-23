// Package resources controls admission of expensive leaf operations across all
// callers. Never hold a reservation while waiting for another reservation.
package resources

import (
	"context"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"

	"app/internal/progress"
)

// Cost is an estimate, not a process memory or hardware driver limit.
type Cost struct{ CPU, MiB, GPU int }
type Manager struct {
	pressure bool
	budget   Cost
	mu       sync.Mutex
	used     Cost
	waiters  []*request
}
type request struct {
	cost     Cost
	ready    chan struct{}
	bypasses int
}

func New(budget Cost) *Manager {
	return &Manager{budget: Cost{max(1, budget.CPU), max(1, budget.MiB), max(1, budget.GPU)}}
}

var App = New(Cost{CPU: max(2, runtime.GOMAXPROCS(0)-1), MiB: memoryBudget(), GPU: 1})

func (m *Manager) Budget() Cost { return m.budget }
func (m *Manager) Usage() Cost  { m.mu.Lock(); defer m.mu.Unlock(); return m.used }

func (m *Manager) dispatch() {
	for len(m.waiters) > 0 {
		if m.pressure && m.used != (Cost{}) {
			return
		}
		// Permit independent work, but reserve the next available capacity for
		// a request once it has yielded one CPU-sized batch.
		i := 0
		for ; i < len(m.waiters); i++ {
			candidate := m.waiters[i]
			c := candidate.cost
			if m.used.CPU+c.CPU <= m.budget.CPU && m.used.MiB+c.MiB <= m.budget.MiB && m.used.GPU+c.GPU <= m.budget.GPU {
				break
			}
			if candidate.bypasses >= m.budget.CPU {
				return
			}
		}
		if i == len(m.waiters) {
			return
		}
		for _, skipped := range m.waiters[:i] {
			skipped.bypasses++
		}
		w := m.waiters[i]
		c := w.cost
		m.waiters = slices.Delete(m.waiters, i, i+1)
		m.used.CPU += c.CPU
		m.used.MiB += c.MiB
		m.used.GPU += c.GPU
		close(w.ready)
	}
}

func (m *Manager) Acquire(ctx context.Context, cost Cost) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	b := m.budget
	c := Cost{min(b.CPU, max(0, cost.CPU)), min(b.MiB, max(0, cost.MiB)), min(b.GPU, max(0, cost.GPU))}
	w := &request{cost: c, ready: make(chan struct{})}
	m.mu.Lock()
	m.waiters = append(m.waiters, w)
	m.dispatch()
	m.mu.Unlock()
	release := sync.OnceFunc(func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.used.CPU -= c.CPU
		m.used.MiB -= c.MiB
		m.used.GPU -= c.GPU
		m.dispatch()
	})
	select {
	case <-w.ready:
		return release, nil
	default:
	}
	defer progress.KeepAlive(ctx)()
	select {
	case <-w.ready:
		return release, nil
	case <-ctx.Done():
		m.mu.Lock()
		for i, p := range m.waiters {
			if p == w {
				m.waiters = append(m.waiters[:i], m.waiters[i+1:]...)
				m.dispatch()
				m.mu.Unlock()
				return nil, ctx.Err()
			}
		}
		m.mu.Unlock()
		release()
		return nil, ctx.Err()
	}
}

func FFmpegCost(path string, args []string) (Cost, bool) {
	name := strings.TrimSuffix(strings.ToLower(filepath.Base(path)), ".exe")
	if !strings.HasPrefix(name, "ffmpeg") {
		return Cost{}, false
	}
	cost := Cost{CPU: 4, MiB: 512}
	for _, a := range args {
		switch a {
		case "-version", "-encoders", "-filters", "-hwaccels", "-help", "-h":
			return Cost{}, false
		case "-hwaccel", "-init_hw_device":
			cost.GPU = 1
		}
		if strings.HasSuffix(a, "_nvenc") || strings.HasSuffix(a, "_qsv") || strings.HasSuffix(a, "_amf") {
			cost.GPU = 1
		}
	}
	return cost, true
}

// UpdateLoad serializes heavy work under sustained pressure. Always allow one
// operation through to avoid starving requests on permanently busy hosts.
func (m *Manager) UpdateLoad(cpu, ram, gpu int) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if cpu >= 90 || ram >= 85 || gpu >= 90 {
		m.pressure = true
	} else if cpu < 75 && ram < 80 && gpu < 75 {
		m.pressure = false
	}
	m.dispatch()
	return m.pressure
}
