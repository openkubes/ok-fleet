package app

import (
	"testing"
	"time"

	"github.com/openkubes/ok-fleet/internal/fleet"
	"github.com/openkubes/ok-fleet/internal/kube"
)

func TestFleetHealthCoverage(t *testing.T) {
	now := time.Unix(1000, 0)
	good := kube.Evidence{Read: kube.Responded, Total: 2, Good: 2}
	cases := []struct {
		name       string
		connection kube.State
		nodes, dep kube.Evidence
		age        time.Duration
		want       Health
	}{
		{"complete", kube.Responded, good, good, 0, Healthy},
		{"partial forbidden", kube.Responded, good, kube.Evidence{Read: kube.Forbidden}, 0, Partial},
		{"known degradation", kube.Responded, kube.Evidence{Read: kube.Responded, Total: 1, Bad: 1}, kube.Evidence{Read: kube.Forbidden}, 0, Degraded},
		{"empty", kube.Responded, kube.Evidence{Read: kube.Responded}, kube.Evidence{Read: kube.Responded}, 0, Unknown},
		{"scaled zero", kube.Responded, good, kube.Evidence{Read: kube.Responded, Total: 1, ScaledToZero: 1}, 0, Healthy},
		{"truncated", kube.Responded, good, kube.Evidence{Read: kube.Responded, Total: 1, Good: 1, Truncated: true}, 0, Partial},
		{"unreachable", kube.Offline, kube.Evidence{}, kube.Evidence{}, 0, Unknown},
		{"stale", kube.Responded, good, good, Freshness, Stale},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := Snapshot{Observed: now.Add(-c.age), Summary: kube.Summary{
				Connection: kube.Result{State: c.connection}, Nodes: c.nodes, Deployments: c.dep,
			}}
			if got := s.Health(now); got != c.want {
				t.Fatalf("got %s, want %s", got, c.want)
			}
		})
	}
}

func TestMonitorReservesActiveCapacityAndRejectsLateSamples(t *testing.T) {
	m := NewMonitor()
	now := time.Unix(1000, 0)
	var entries []fleet.Entry
	for i := range FleetLimit + 1 {
		e := fleet.Entry{ID: fleet.ID{Source: "/fixture", Context: string(rune('a' + i))}}
		if m.Enable(e, nil, now) != (i < FleetLimit) {
			t.Fatal("wrong capacity result")
		}
		entries = append(entries, e)
	}
	first := m.Next(now, fleet.ID{})
	if len(first) != capacity-1 {
		t.Fatalf("background occupied %d slots", len(first))
	}
	preferred := entries[8].ID
	active := m.Next(now, preferred)
	if len(active) != 1 || active[0].ID != preferred {
		t.Fatal("selected target did not get reserved slot")
	}
	if len(m.Next(now, preferred)) != 0 {
		t.Fatal("duplicate scheduled")
	}
	r := PollResult{poll: active[0], Summary: kube.Summary{Connection: kube.Result{State: kube.Offline}}}
	if !m.Apply(r, now) || m.Apply(r, now) {
		t.Fatal("poll must be accepted exactly once")
	}
	m.Retry(preferred, now)
	retry := m.Next(now, preferred)
	if len(retry) != 1 || retry[0].ID != preferred || retry[0].token == active[0].token {
		t.Fatal("retry must schedule the selected target with a new token")
	}
	if m.Apply(r, now) {
		t.Fatal("old result replaced a retry")
	}
}

func TestMonitorKeepsLastEvaluatedHealthAcrossOutage(t *testing.T) {
	m := NewMonitor()
	now := time.Unix(1000, 0)
	e := fleet.Entry{ID: fleet.ID{Source: "/fixture", Context: "managed"}}
	m.Enable(e, nil, now)
	first := m.Next(now, e.ID)[0]
	ok := kube.Evidence{Read: kube.Responded, Total: 1, Good: 1}
	m.Apply(PollResult{poll: first, Summary: kube.Summary{
		Connection: kube.Result{State: kube.Responded}, Nodes: ok, Deployments: ok,
	}}, now.Add(time.Second))
	secondTime := now.Add(time.Minute)
	next := m.Next(secondTime, e.ID)[0]
	m.Apply(PollResult{poll: next, Summary: kube.Summary{Connection: kube.Result{State: kube.Offline}}}, secondTime)
	status, _ := m.Status(e.ID)
	if status.Latest.Health(secondTime) != Unknown || status.LastEvaluated.Health(secondTime) != Healthy ||
		status.LastEvaluated.Observed != now {
		t.Fatalf("latest and last-known samples were conflated: %+v", status)
	}
}
