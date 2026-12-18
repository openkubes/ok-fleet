package forwarding

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/openkubes/ok-fleet/internal/fleet"
	"github.com/openkubes/ok-fleet/internal/resource"
)

type Target struct {
	ID            fleet.ID
	Cluster       string
	Kind          resource.Kind
	Resource, Pod resource.Key
	PortName      string
	Remote, Local uint16
}

type Status struct {
	ID uint64
	Target
	Address        string
	State, Reason  string
	Started, Ended time.Time
}

type task struct {
	status Status
	cancel context.CancelFunc
}

type Manager struct {
	mu      sync.Mutex
	next    uint64
	tasks   []*task
	workers sync.WaitGroup
}

func (m *Manager) Start(ctx context.Context, target Target, serve func(context.Context, func(uint16)) error) (uint64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var active int
	for _, t := range m.tasks {
		if t.status.Ended.IsZero() {
			active++
		}
	}
	if active >= 8 {
		return 0, errors.New("eight forwards are already active")
	}
	if len(m.tasks) >= 32 {
		m.tasks = slices.DeleteFunc(m.tasks, func(t *task) bool { return !t.status.Ended.IsZero() })
	}
	ctx, cancel := context.WithCancel(ctx)
	m.next++
	t := &task{cancel: cancel, status: Status{
		ID: m.next, Target: target, Address: bindAddress, State: "Starting", Started: time.Now(),
	}}
	m.tasks = append(m.tasks, t)
	m.workers.Go(func() {
		defer cancel()
		err := serve(ctx, func(port uint16) {
			m.mu.Lock()
			defer m.mu.Unlock()
			if ctx.Err() == nil {
				t.status.Local, t.status.State = port, "Ready"
			}
		})
		m.mu.Lock()
		defer m.mu.Unlock()
		t.status.Ended = time.Now()
		if ctx.Err() != nil || err == nil {
			t.status.State = "Stopped"
		} else {
			t.status.State, t.status.Reason = "Failed", err.Error()
		}
	})
	return t.status.ID, nil
}

func (m *Manager) Snapshot() []Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Status, 0, len(m.tasks))
	for _, t := range m.tasks {
		out = append(out, t.status)
	}
	return out
}

func (m *Manager) Stop(id uint64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, t := range m.tasks {
		if t.status.ID == id && t.status.Ended.IsZero() {
			t.status.State = "Stopping"
			t.cancel()
			return
		}
	}
}

// Close stops the running sessions and waits for their listeners to close.
// The owner serializes Start and Close in its UI event loop.
func (m *Manager) Close() {
	m.mu.Lock()
	for _, t := range m.tasks {
		t.cancel()
	}
	m.mu.Unlock()
	m.workers.Wait()
}
