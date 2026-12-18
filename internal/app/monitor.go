package app

import (
	"context"
	"fmt"
	"hash/fnv"
	"strings"
	"time"

	"github.com/openkubes/ok-fleet/internal/fleet"
	"github.com/openkubes/ok-fleet/internal/kube"
)

const (
	FleetLimit    = 11
	Freshness     = 90 * time.Second
	refreshPeriod = 30 * time.Second
	capacity      = 4
)

type Health string

const (
	Healthy  Health = "Healthy"
	Degraded Health = "Degraded"
	Partial  Health = "Partial"
	Unknown  Health = "Unknown"
	Stale    Health = "Stale"
)

type Snapshot struct {
	Observed time.Time
	Summary  kube.Summary
}

func (s Snapshot) Health(now time.Time) Health {
	if !s.Observed.IsZero() && now.Sub(s.Observed) >= Freshness {
		return Stale
	}
	n, d := s.Summary.Nodes, s.Summary.Deployments
	switch {
	case s.Summary.Connection.State != kube.Responded:
		return Unknown
	case n.Bad+d.Bad > 0:
		return Degraded
	case n.Complete() && d.Complete() && n.Total > 0 && d.Total > 0 && n.Good+d.Good > 0:
		return Healthy
	case n.Total+d.Total > 0:
		return Partial
	default:
		return Unknown
	}
}

type Status struct {
	Latest, LastEvaluated Snapshot
	Checking              bool
}

type watched struct {
	session  *Session
	revision fleet.Revision
	due      time.Time
	pending  uint64
	status   Status
}

// Monitor is owned by the UI update loop. Poll commands return values and
// cannot update this state directly.
type Monitor struct {
	targets map[fleet.ID]*watched
	order   []fleet.ID
	token   uint64
}

func NewMonitor() *Monitor {
	return &Monitor{targets: make(map[fleet.ID]*watched)}
}

// Session returns the active read session for a foreground view.
func (m *Monitor) Session(id fleet.ID) *Session {
	if t := m.targets[id]; t != nil {
		return t.session
	}
	return nil
}

func (m *Monitor) Count() int { return len(m.targets) }

func (m *Monitor) Status(id fleet.ID) (Status, bool) {
	t, ok := m.targets[id]
	if !ok {
		return Status{}, false
	}
	return t.status, true
}

func (m *Monitor) Enable(e fleet.Entry, session *Session, now time.Time) bool {
	if m.Count() >= FleetLimit || m.targets[e.ID] != nil {
		return false
	}
	m.targets[e.ID] = &watched{session: session, revision: e.Revision, due: now}
	m.order = append(m.order, e.ID)
	return true
}

func (m *Monitor) Remove(id fleet.ID) {
	if t := m.targets[id]; t != nil {
		t.session.Close()
		delete(m.targets, id)
		for i, entry := range m.order {
			if entry == id {
				m.order = append(m.order[:i], m.order[i+1:]...)
				break
			}
		}
	}
}

func (m *Monitor) Close() {
	for id, t := range m.targets {
		t.session.Close()
		delete(m.targets, id)
	}
	m.order = nil
}

func (m *Monitor) Retry(id fleet.ID, now time.Time) {
	if t := m.targets[id]; t != nil && t.pending == 0 {
		t.due = now
	}
}

type Poll struct {
	ID       fleet.ID
	revision fleet.Revision
	token    uint64
	session  *Session
	started  time.Time
}

type PollResult struct {
	poll    Poll
	Summary kube.Summary
	Err     error
}

func (p Poll) Run(ctx context.Context) PollResult {
	summary, err := p.session.FleetSummary(ctx)
	return PollResult{poll: p, Summary: summary, Err: err}
}

func (r PollResult) Target() fleet.ID { return r.poll.ID }

func (m *Monitor) Next(now time.Time, preferred fleet.ID) []Poll {
	var all, background int
	for id, t := range m.targets {
		if t.pending != 0 {
			all++
			if id != preferred {
				background++
			}
		}
	}
	var jobs []Poll
	start := func(id fleet.ID) bool {
		t := m.targets[id]
		if t == nil || t.pending != 0 || t.due.After(now) || all >= capacity {
			return false
		}
		m.token++
		t.pending = m.token
		t.status.Checking = true
		jobs = append(jobs, Poll{ID: id, revision: t.revision, token: m.token, session: t.session, started: now})
		all++
		return true
	}
	start(preferred)
	for _, id := range m.order {
		if background >= capacity-1 || all >= capacity {
			break
		}
		if id != preferred && start(id) {
			background++
		}
	}
	return jobs
}

// Apply rejects a reply from any previous monitoring session, even after reusing an ID.
func (m *Monitor) Apply(r PollResult, now time.Time) bool {
	t := m.targets[r.poll.ID]
	if t == nil || t.pending != r.poll.token || t.revision != r.poll.revision {
		return false
	}
	if r.Err != nil {
		m.Remove(r.poll.ID)
		return true
	}
	t.pending = 0
	t.status.Checking = false
	t.status.Latest = Snapshot{Observed: r.poll.started, Summary: r.Summary}
	if h := t.status.Latest.Health(now); h == Healthy || h == Degraded {
		t.status.LastEvaluated = t.status.Latest
	}
	delay := refreshPeriod + jitter(r.poll.ID)
	if r.Summary.Connection.State != kube.Responded {
		delay = min(60*time.Second, 2*delay)
	}
	t.due = now.Add(delay)
	return true
}

func jitter(id fleet.ID) time.Duration {
	h := fnv.New32a()
	_, _ = h.Write([]byte(id.Source + "\x00" + id.Context))
	return time.Duration(int(h.Sum32()%7)-3) * time.Second
}

// Reason summarizes the evidence behind the displayed state.
func (s Snapshot) Reason(now time.Time) string {
	switch s.Summary.Connection.State {
	case kube.Offline:
		return "HTTPS endpoint could not be reached"
	case kube.TimedOut:
		return "HTTPS request timed out"
	case kube.TLSRejected:
		return "TLS peer verification failed"
	case kube.Unauthorized:
		return "API rejected the configured credentials"
	case "":
		return "Waiting for the first API check"
	case kube.Responded:
	default:
		return string(s.Summary.Connection.State)
	}
	switch s.Health(now) {
	case Stale:
		return "Last readiness observation is stale"
	case Degraded:
		n, d := s.Summary.Nodes.Bad, s.Summary.Deployments.Bad
		return fmt.Sprintf("%d nodes not ready · %d deployments below desired", n, d)
	case Healthy:
		return "Observed nodes and deployments are ready"
	}
	var reasons []string
	for _, check := range []struct {
		name string
		ev   kube.Evidence
	}{{"Nodes", s.Summary.Nodes}, {"Deployments", s.Summary.Deployments}} {
		switch {
		case check.ev.Read == "":
			reasons = append(reasons, check.name+" unchecked")
		case check.ev.Read != kube.Responded:
			reasons = append(reasons, check.name+" "+string(check.ev.Read))
		case check.ev.Truncated:
			reasons = append(reasons, check.name+" page limit reached")
		case check.ev.Unknown != 0:
			reasons = append(reasons, check.name+" readiness unknown")
		case check.ev.Total == 0:
			reasons = append(reasons, check.name+" empty")
		}
	}
	return strings.Join(reasons, " · ")
}
