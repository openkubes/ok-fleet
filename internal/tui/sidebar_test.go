package tui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/openkubes/ok-fleet/internal/app"
	"github.com/openkubes/ok-fleet/internal/fleet"
	"github.com/openkubes/ok-fleet/internal/kube"
	"github.com/openkubes/ok-fleet/internal/resource"
)

func TestSidebarObservation(t *testing.T) {
	now := time.Unix(1000, 0)
	ready := kube.Evidence{Read: kube.Responded, Total: 1, Good: 1}
	unready := kube.Evidence{Read: kube.Responded, Total: 1, Bad: 1}
	empty := kube.Evidence{Read: kube.Responded}
	forbidden := kube.Evidence{Read: kube.Forbidden}
	unavailable := kube.Evidence{Read: kube.Unavailable}
	for _, tc := range []struct {
		name               string
		probe              kube.State
		nodes, deployments kube.Evidence
		age                time.Duration
		tone               resource.Condition
		coverage           app.Coverage
		badge, reason      string
	}{
		{"healthy", kube.Responded, ready, ready, 0, resource.Healthy, app.CoverageComplete, "", "Nodes ready"},
		{"empty is complete", kube.Responded, ready, empty, 0, resource.Healthy, app.CoverageComplete, "", "Deployments empty"},
		{"degraded", kube.Responded, unready, ready, 0, resource.Degraded, app.CoverageComplete, "", "Nodes 1 not ready"},
		{"partial", kube.Responded, ready, unavailable, 0, resource.Pending, app.CoveragePartial, "Partial", "Deployments api unavailable"},
		{"restricted and degraded", kube.Responded, unready, forbidden, 0, resource.Degraded, app.CoveragePartial, "RBAC", "Deployments forbidden"},
		{"restricted version probe", kube.Forbidden, ready, ready, 0, resource.Healthy, app.CoverageComplete, "RBAC", "Version probe · Forbidden"},
		{"unavailable", kube.Responded, unavailable, unavailable, 0, resource.Pending, app.CoverageUnavailable, "No data", "Nodes api unavailable"},
		{"stale", kube.Responded, ready, ready, app.Freshness, resource.Pending, app.CoverageStale, "Stale", "Readiness observations are stale"},
		{"stale and restricted", kube.Responded, ready, forbidden, app.Freshness, resource.Pending, app.CoverageStale, "Stale/RBAC", "Readiness observations are stale"},
		{"stale generation", kube.Responded, ready, kube.Evidence{Read: kube.Responded, Total: 1, Stale: 1}, 0, resource.Pending, app.CoveragePartial, "Stale", "Deployments 1 stale generations"},
		{"offline", kube.Offline, kube.Evidence{}, kube.Evidence{}, 0, resource.Failed, app.CoverageUnchecked, "Offline", "HTTPS endpoint could not be reached"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := sidebarObservation(app.Status{Latest: app.Snapshot{
				Observed: now.Add(-tc.age),
				Summary: kube.Summary{
					Connection: kube.Result{State: tc.probe}, Nodes: tc.nodes, Deployments: tc.deployments,
				},
			}}, now)
			if state.tone != tc.tone || state.coverage != tc.coverage || state.badge != tc.badge {
				t.Fatalf("unexpected sidebar status %+v", state)
			}
			if !strings.Contains(strings.Join(state.reasons, " "), tc.reason) {
				t.Errorf("selected reasons = %q, want %q", state.reasons, tc.reason)
			}
			m := &Model{}
			lines := m.sidebarDetails(state, 17)
			var plain []string
			for _, line := range lines {
				if ansi.StringWidth(line) > 17 {
					t.Errorf("detail exceeds sidebar width: %q", ansi.Strip(line))
				}
				plain = append(plain, strings.TrimSpace(ansi.Strip(line)))
			}
			text := strings.Join(plain, " ")
			if !strings.Contains(text, string(tc.coverage)) || !strings.Contains(text, tc.reason) {
				t.Errorf("selected detail %q should include %q and %q", text, tc.coverage, tc.reason)
			}
		})
	}
}

func TestFleetSidebarDensityKeepsSelectionVisible(t *testing.T) {
	m := New(t.Context(), nil, "Fixture Fleet")
	for i := range 12 {
		m.fleetRows = append(m.fleetRows, fleet.Entry{
			ID:        fleet.ID{Context: fmt.Sprintf("ctx-%02d", i)},
			FleetName: fmt.Sprintf("target-%02d", i),
		})
	}
	now := time.Unix(1000, 0)
	for _, selected := range []int{0, 5, 11} {
		m.active = selected
		lines := m.fleetSidebar(26, 10, now)
		var targets, details int
		for i, line := range lines {
			plain := ansi.Strip(line)
			if strings.Contains(plain, "target-") {
				targets++
			}
			if strings.HasPrefix(plain, "›") {
				if !strings.Contains(plain, m.fleetRows[selected].FleetName) ||
					i+1 >= len(lines) || !strings.Contains(ansi.Strip(lines[i+1]), "Not connected") {
					t.Fatalf("selection %d has mismatched row or detail: %q", selected, lines)
				}
			}
			if strings.Contains(plain, "Not connected") {
				details++
			}
		}
		if len(lines) != 10 || targets != 8 || details != 1 || !strings.Contains(strings.Join(lines, ""), "›") {
			t.Errorf("selection %d: want eight target rows with one extra detail row, got %q", selected, lines)
		}
		if tiny := m.fleetSidebar(17, 2, now); len(tiny) != 2 || !strings.Contains(tiny[1], "›") {
			t.Errorf("selection %d should remain visible in two rows, got %q", selected, tiny)
		}
	}
}
