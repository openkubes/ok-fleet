package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/openkubes/ok-fleet/internal/ai"
	"github.com/openkubes/ok-fleet/internal/app"
	"github.com/openkubes/ok-fleet/internal/fleet"
	"github.com/openkubes/ok-fleet/internal/topology"
)

// fakeAI records every bundle it receives.
type fakeAI struct {
	sent   []ai.Bundle
	answer string
	err    error
	remote bool
}

func (f *fakeAI) Name() string        { return "fake model" }
func (f *fakeAI) Destination() string { return "https://ai.invalid/v1/messages (remote)" }
func (f *fakeAI) Remote() bool        { return f.remote }
func (f *fakeAI) Explain(_ context.Context, b ai.Bundle) (string, error) {
	f.sent = append(f.sent, b)
	return f.answer, f.err
}

// diagFleet: a host cluster whose VM backs a NotReady tenant node, a failing
// workload, and a cluster without metrics.
func diagFleet() topology.Snapshot {
	fresh := topology.FeedFresh
	host := topology.ClusterView{ID: fleet.ID{Source: "/k/infra.yaml", Context: "infra"}, Name: "infra", Watch: topology.WatchLive, Sync: topology.SyncSynced,
		Metrics: fresh, KubeVirt: topology.KubeVirtLive, Guest: fresh,
		Nodes: []topology.Node{{Name: "host-1", Ready: true, CPU: meter(2, 16, fresh), Mem: meter(8, 64, fresh)}},
		VMs:   []topology.VM{{Namespace: "tenant", Name: "tenant-cp-1", Status: "Stopped", RunStrategy: "Always"}}}
	tenant := topology.ClusterView{ID: fleet.ID{Source: "/k/tenant.yaml", Context: "tenant"}, Name: "tenant", Watch: topology.WatchLive, Sync: topology.SyncSynced,
		Metrics: topology.FeedAbsent, KubeVirt: topology.KubeVirtAbsent,
		Nodes: []topology.Node{{Name: "tenant-cp-1", Ready: false, ProviderID: "kubevirt://tenant-cp-1"},
			{Name: "tenant-w-1", Ready: true, Pods: []topology.Pod{{UID: "p", Name: "api-1", Namespace: "app", OwnerKind: "ReplicaSet", OwnerName: "api-x", Phase: topology.PhaseRunning, Reason: "CrashLoopBackOff"}}}}}
	return topology.Snapshot{Clusters: []topology.ClusterView{host, tenant}}
}

func diagModel(t *testing.T, p ai.Provider) *Model {
	t.Helper()
	m := &Model{width: 200, height: 60, dark: true}
	m.SetAI(p, ai.Findings)
	m.enterLiveTopology(topology.NewFixtureSource(topology.Scenario{Name: "diag", Frames: []topology.Snapshot{diagFleet()}}))
	m.topo.diag, m.topo.table = true, true
	m.syncLive()
	return m
}

func TestDiagnoseTableShowsFindingsAndCoverage(t *testing.T) {
	m := diagModel(t, nil)
	f := plain(m, 220, 60)
	for _, want := range []string{"read-only diagnostics", "1 critical", "coverage gaps (1) — not assessed, not healthy:", "tenant: node utilization absent",
		"AI explanation off (--ai-provider)", "SEVERITY", "SUBJECT", "RULE", "node-not-ready", "vm-not-running", "pod-failing",
		"it runs as VM tenant/tenant-"} {
		if !strings.Contains(f, want) {
			t.Fatalf("diagnose table missing %q\n%s", want, f)
		}
	}
	keys := m.tableKeys()
	if len(keys) != 3 || m.topo.sel != keys[0] || !strings.HasPrefix(keys[0].name, "node-not-ready|") {
		t.Fatalf("first row is the critical finding: %+v", keys)
	}
	m.screen = topologyScreen
	m.key(tea.KeyPressMsg{Code: '/', Text: "/"})
	for _, r := range "crash" {
		m.key(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	m.key(tea.KeyPressMsg{Code: tea.KeyEnter})
	if rows := m.diagRows(); len(rows) != 1 || rows[0].Rule != "pod-failing" {
		t.Fatalf("filter rows = %+v", rows)
	}
}

func TestFindingDetailsEvidenceCorrelationAndCopy(t *testing.T) {
	m := diagModel(t, nil)
	m.topologyKey("enter")
	d := plain(m, 200, 60)
	for _, want := range []string{"FINDING", "critical", "node-not-ready", "Evidence", "E1", "Ready = false", "VM status = Stopped",
		"Correlated", "infra  VirtualMachine tenant/tenant-cp-1", "Not assessed in tenant: node utilization absent",
		"Next steps", "read-only · shown, never run · 1–9 copies", " 1 kubectl --kubeconfig /k/tenant.yaml --context tenant describe node tenant-cp-1",
		"kubectl --kubeconfig /k/infra.yaml --context infra -n tenant describe vmi tenant-cp-1", "AI interpretation", "off — start ok2 with --ai-provider"} {
		if !strings.Contains(d, want) {
			t.Fatalf("details missing %q\n%s", want, d)
		}
	}
	cmd := m.topologyKey("1")
	if cmd == nil || !strings.Contains(plain(m, 200, 60), "copied to the clipboard: kubectl") {
		t.Fatal("1 copies the first next step")
	}
	if m.topologyKey("9") != nil {
		t.Fatal("a missing next step copies nothing")
	}
	if m.topologyKey("a") != nil || m.topo.ai.stage != aiIdle {
		t.Fatal("without a provider, a does nothing")
	}
	m.topologyKey("esc")
	if m.topo.drill {
		t.Fatal("Esc returns to the findings")
	}
}

func TestAIExplanationIsPreviewedConsentedAndValidated(t *testing.T) {
	p := &fakeAI{remote: true, answer: "node-1 on cluster-1 is down because virtualmachine-1 on cluster-2 is Stopped [E1][E2]; see also [E77]."}
	m := diagModel(t, p)
	m.topologyKey("enter")
	if m.topologyKey("a") != nil || m.topo.ai.stage != aiPreview || len(p.sent) != 0 {
		t.Fatal("a only opens the preview; nothing is sent")
	}
	pv := plain(m, 200, 200)
	for _, want := range []string{"SEND TO AI?", "exactly this payload", "https://ai.invalid/v1/messages (remote)", "share level findings",
		"This leaves your workstation.", "Enter send · Esc cancel", `"rule": "node-not-ready"`, "Node cluster-1/node-1", `"id": "E1"`} {
		if !strings.Contains(pv, want) {
			t.Fatalf("preview missing %q\n%s", want, pv)
		}
	}
	for _, leak := range []string{"tenant-cp-1", "/k/", "--context", "kubectl", "infra"} {
		if strings.Contains(pv[strings.Index(pv, "{"):], leak) {
			t.Fatalf("pseudonymized payload leaks %q\n%s", leak, pv)
		}
	}
	m.topologyKey("esc")
	if m.topo.ai.stage != aiIdle || len(p.sent) != 0 {
		t.Fatal("Esc cancels without sending")
	}
	m.topologyKey("a")
	cmd := m.topologyKey("enter")
	if cmd == nil || m.topo.ai.stage != aiWaiting {
		t.Fatal("Enter sends")
	}
	msg := cmd()
	if len(p.sent) != 1 || p.sent[0].JSON() != m.topo.ai.bundle.JSON() {
		t.Fatal("exactly the previewed bundle is sent")
	}
	m.Update(msg)
	d := plain(m, 200, 200)
	if !strings.Contains(d, "tenant-cp-1 on tenant is down because tenant-cp-1 on infra is Stopped [E1][E2]") ||
		!strings.Contains(d, "cites evidence that does not exist: E77") || !strings.Contains(d, "unverified · recommendations only") {
		t.Fatalf("answer\n%s", d)
	}
	// A stale answer (older request) is ignored.
	m.Update(aiAnswerMsg{seq: 0, answer: "old"})
	if strings.Contains(plain(m, 200, 200), "old") {
		t.Fatal("stale answers are ignored")
	}
	// Failures are shown, never retried with another provider.
	p.err = errors.New("anthropic answered HTTP 529")
	m.topologyKey("a")
	m.Update(m.topologyKey("enter")())
	if d := plain(m, 200, 200); !strings.Contains(d, "AI explanation failed: anthropic answered HTTP 529") || len(p.sent) != 2 {
		t.Fatalf("failure\n%s", d)
	}
}

func TestDiagnoseCommandTitleAndBranding(t *testing.T) {
	m := New(t.Context(), app.New(fleet.Inputs{}), "OpenKubes OK Fleet")
	t.Cleanup(m.Close)
	m.Update(tea.WindowSizeMsg{Width: 160, Height: 40})
	for _, cmd := range []string{":diagnose", ":diag"} {
		view := runCommand(t, m, cmd)
		if m.screen != topologyScreen || m.topo == nil || !m.topo.diag || !strings.Contains(view, "OpenKubes OK Fleet  |  Diagnostics") || !strings.Contains(view, "DIAGNOSTICS") {
			t.Fatalf("%s\n%s", cmd, view)
		}
	}
	m.Update(key(':'))
	if l := ansi.Strip(strings.Join(m.paletteLines(), "\n")); !strings.Contains(l, ":diagnose") {
		t.Fatal("palette lists :diagnose")
	}
}

func TestLateAnswersAfterReopeningAreIgnoredAndVanishedPreviewsDoNotSend(t *testing.T) {
	p := &fakeAI{answer: "first [E1]"}
	m := diagModel(t, p)
	m.topologyKey("enter")
	m.topologyKey("a")
	late := m.topologyKey("enter") // request 1 in flight
	// Reopen :diagnose (a new view state) and start a second request.
	m.enterLiveTopology(topology.NewFixtureSource(topology.Scenario{Name: "diag", Frames: []topology.Snapshot{diagFleet()}}))
	m.topo.diag, m.topo.table = true, true
	m.syncLive()
	m.topologyKey("down")
	m.topologyKey("enter")
	m.topologyKey("a")
	p.answer = "second [E1]"
	current := m.topologyKey("enter")
	m.Update(late()) // the first request's answer arrives late
	if m.topo.ai.stage != aiWaiting {
		t.Fatal("a late answer of another request must not be shown")
	}
	m.Update(current())
	if d := plain(m, 200, 200); !strings.Contains(d, "second [E1]") || !strings.Contains(d, "Evidence as sent") {
		t.Fatalf("current answer with its evidence\n%s", d)
	}

	// A preview whose finding vanished is not sent by Enter.
	m2 := diagModel(t, p)
	m2.topologyKey("enter")
	m2.topologyKey("a")
	m2.topo.sel.name = "vanished"
	m2.topo.ai.key = m2.topo.sel
	sent := len(p.sent)
	if cmd := m2.topologyKey("enter"); cmd != nil || len(p.sent) != sent {
		t.Fatal("Enter must not send a preview that is no longer shown")
	}
}

func TestPayloadCarriesOnlyTheFindingsClusterCoverageAndTheDiagnosticsFooter(t *testing.T) {
	p := &fakeAI{}
	m := diagModel(t, p)
	m.screen = topologyScreen
	if !strings.Contains(m.topologyFooter(), "Enter Evidence") {
		t.Fatalf("table footer: %q", m.topologyFooter())
	}
	for m.topo.sel.name == "" || !strings.HasPrefix(m.topo.sel.name, "vm-not-running|") {
		m.topologyKey("down")
	}
	m.topologyKey("enter")
	if f := m.topologyFooter(); !strings.Contains(f, "1–9 Copy command") || strings.Contains(f, "Esc Topology") {
		t.Fatalf("details footer: %q", f)
	}
	m.topologyKey("a")
	if !strings.Contains(m.topologyFooter(), "Enter Send to AI") {
		t.Fatal("preview footer")
	}
	b := m.topo.ai.bundle
	if len(b.Findings) != 1 || b.Findings[0].Rule != "vm-not-running" || len(b.Coverage) != 0 {
		t.Fatalf("the infra finding must not carry the tenant cluster's coverage gap: %+v", b)
	}
}

// Live observation (owner, ea8209b): while the AI analysed two failing Vault
// Pods, the finding changed to one. The analysis keeps its evidence snapshot,
// shows when it was made, flags the change and never re-sends on its own.
func TestChangedEvidenceAfterAnalysisIsFlaggedWithoutResending(t *testing.T) {
	vault := func(n int) topology.Snapshot {
		snap := diagFleet()
		c := &snap.Clusters[1]
		c.Nodes[1].Pods = nil
		for i := range n {
			c.Nodes[1].Pods = append(c.Nodes[1].Pods, topology.Pod{UID: fmt.Sprint("v", i), Name: fmt.Sprint("vault-", i), Namespace: "vault",
				OwnerKind: "StatefulSet", OwnerName: "vault", Phase: topology.PhaseRunning, Reason: "CrashLoopBackOff"})
		}
		return snap
	}
	p := &fakeAI{answer: "## Observed\nTwo Pods fail [E3]."}
	m := &Model{width: 200, height: 60, dark: true}
	m.SetAI(p, ai.Findings)
	src := topology.NewFixtureSource(topology.Scenario{Name: "vault", Frames: []topology.Snapshot{vault(2), vault(1), vault(0)}})
	m.enterLiveTopology(src)
	m.topo.diag, m.topo.table = true, true
	m.syncLive()
	at := time.Date(2026, 12, 20, 10, 11, 12, 0, time.Local)
	m.now = func() time.Time { return at }
	for !strings.HasPrefix(m.topo.sel.name, "pod-failing|") {
		m.topologyKey("down")
	}
	m.topologyKey("enter")
	m.topologyKey("a")
	m.Update(m.topologyKey("enter")())
	d := plain(m, 200, 200)
	if !strings.Contains(d, "analysed at 10:11:12") || strings.Contains(d, "Evidence changed since analysis") {
		t.Fatalf("unchanged evidence: no indicator\n%s", d)
	}

	src.Advance() // two failing Pods become one
	m.syncLive()
	d = plain(m, 200, 200)
	for _, want := range []string{"Evidence changed since analysis — refresh recommended.", "analysed at 10:11:12",
		"failing Pods = 1", "Evidence as sent", "failing Pods = 2", "Two Pods fail"} {
		if !strings.Contains(d, want) {
			t.Fatalf("changed evidence: missing %q\n%s", want, d)
		}
	}
	if len(p.sent) != 1 || m.topo.ai.stage != aiDone {
		t.Fatal("a change must never re-send to the AI")
	}

	src.Advance() // the finding disappears altogether
	m.syncLive()
	d = plain(m, 200, 200)
	if !strings.Contains(d, "no longer holds") || !strings.Contains(d, "Evidence changed since analysis") || !strings.Contains(d, "failing Pods = 2") || len(p.sent) != 1 {
		t.Fatalf("vanished finding keeps the analysis and its snapshot\n%s", d)
	}
}
