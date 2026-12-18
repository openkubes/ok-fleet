package topology

import "sync"

// Source produces coalesced topology snapshots. Every implementation is
// read-only: a Source never mutates a cluster, triggers a rollout, or performs
// any write. The TUI depends on this interface alone, so the deterministic
// fixture source (this run) and a future bounded-watch live source are
// interchangeable without touching the view.
type Source interface {
	// Snapshot returns the current coalesced view. Non-blocking.
	Snapshot() Snapshot
	// Updates delivers a snapshot whenever the observed state changes, already
	// coalesced to avoid terminal flicker. Closed by Stop.
	Updates() <-chan Snapshot
	// Stop releases all watches/timers. Idempotent.
	Stop()
}

// FixtureSource replays a deterministic Scenario. It performs no I/O and holds
// no cluster connection, so it is safe for the offline Run 7 acceptance gate and
// for unit tests. Frames advance only via Advance, which keeps tests fully
// deterministic (no wall-clock dependence).
type FixtureSource struct {
	scenario Scenario
	idx      int
	updates  chan Snapshot
	stopOnce sync.Once
	stopped  bool
}

// NewFixtureSource returns a source positioned at the scenario's first frame.
func NewFixtureSource(s Scenario) *FixtureSource {
	return &FixtureSource{scenario: s, updates: make(chan Snapshot, 1)}
}

// Snapshot returns the current frame, or the zero Snapshot for an empty scenario.
func (f *FixtureSource) Snapshot() Snapshot {
	n := len(f.scenario.Frames)
	if n == 0 {
		return Snapshot{}
	}
	i := f.idx
	if i >= n {
		i = n - 1
	}
	return f.scenario.Frames[i]
}

// Updates returns the coalesced update channel.
func (f *FixtureSource) Updates() <-chan Snapshot { return f.updates }

// Advance moves to the next frame and emits it on Updates. It returns false when
// the scenario is already at its last frame (or has been stopped). The send is
// coalesced: a pending, unread update is replaced by the newest frame rather
// than blocking, mirroring the live source's flicker-avoidance contract.
func (f *FixtureSource) Advance() bool {
	if f.stopped || f.idx >= len(f.scenario.Frames)-1 {
		return false
	}
	f.idx++
	frame := f.scenario.Frames[f.idx]
	select {
	case f.updates <- frame:
	default:
		// Drop the stale pending frame, then deliver the newest.
		select {
		case <-f.updates:
		default:
		}
		select {
		case f.updates <- frame:
		default:
		}
	}
	return true
}

// Frames reports the number of frames in the loaded scenario.
func (f *FixtureSource) Frames() int { return len(f.scenario.Frames) }

// Stop closes the update channel exactly once.
func (f *FixtureSource) Stop() {
	f.stopOnce.Do(func() {
		f.stopped = true
		close(f.updates)
	})
}

// Scenario is a named, deterministic sequence of coalesced snapshots.
type Scenario struct {
	Name   string
	Frames []Snapshot
}
