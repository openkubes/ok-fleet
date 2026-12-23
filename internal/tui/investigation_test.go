package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/openkubes/ok-fleet/internal/app"
	"github.com/openkubes/ok-fleet/internal/fleet"
	"github.com/openkubes/ok-fleet/internal/query"
	"github.com/openkubes/ok-fleet/internal/resource"
)

var (
	investigationTime = time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	investigationA    = investigationTarget{Cluster: "lab-a", Namespace: "synthetic", Workload: "same-name"}
)

const investigationJSON = `{
  "invocation_id": "inv-fixture",
  "cluster": "lab-a",
  "namespace": "synthetic",
  "workload": "same-name",
  "generated_at": "2026-12-23T12:00:00Z",
  "effective_time_range": {"start": "2026-12-23T11:00:00Z", "end": "2026-12-23T11:59:59Z"},
  "summary": "The container is in CrashLoopBackOff.",
  "symptoms": [],
  "evidence": [
    {"id": "ev-1", "type": "previous_exit", "source": "observed-state-producer",
     "status": "available", "uri": "evidence://private/exit", "collected_at": "2026-12-23T11:59:59Z"},
    {"id": "ev-2", "type": "ready_replicas", "source": "observed-state-producer",
     "status": "available", "uri": "evidence://private/replicas", "collected_at": "2026-12-23T11:59:59Z"}
  ],
  "probable_causes": [{
    "hypothesis": "Previous container exited with an error.",
    "confidence": "medium", "evidence_refs": ["ev-1"], "contradicting_evidence_refs": ["ev-2"],
    "counter_evidence_status": "found"
  }],
  "recommended_next_steps": [],
  "references": [],
  "provider_capabilities": {"workload_events":true,"workload_logs":false,"cilium_diagnostics":false,"host_journal":false,"node_shell":false}
}`

func investigationFixture(t *testing.T, edit func(map[string]any)) investigationResponse {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal([]byte(investigationJSON), &body); err != nil {
		t.Fatal(err)
	}
	if edit != nil {
		edit(body)
	}
	data, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return investigationResponse{status: 200, invocationID: "inv-fixture", body: data}
}

func TestInvestigationContract(t *testing.T) {
	target, now := investigationA, investigationTime
	payload, err := json.Marshal(target)
	if err != nil || string(payload) != `{"cluster":"lab-a","namespace":"synthetic","workload":"same-name"}` {
		t.Fatalf("unexpected input %s: %v", payload, err)
	}
	for name, edit := range map[string]func(map[string]any){
		"wrong cluster with same workload": func(body map[string]any) { body["cluster"] = "lab-b" },
		"wrong namespace":                  func(body map[string]any) { body["namespace"] = "other" },
		"wrong workload":                   func(body map[string]any) { body["workload"] = "other" },
		"invocation mismatch":              func(body map[string]any) { body["invocation_id"] = "inv-other" },
		"old result":                       func(body map[string]any) { body["generated_at"] = "2026-12-23T11:59:58Z" },
		"missing evidence":                 func(body map[string]any) { delete(body, "evidence") },
		"duplicate evidence": func(body map[string]any) {
			items := body["evidence"].([]any)
			body["evidence"] = append(items, items[0])
		},
		"dangling support": func(body map[string]any) {
			body["probable_causes"].([]any)[0].(map[string]any)["evidence_refs"] = []string{"ev-other"}
		},
		"dangling counter": func(body map[string]any) {
			body["probable_causes"].([]any)[0].(map[string]any)["contradicting_evidence_refs"] = []string{"ev-other"}
		},
		"counter unchecked": func(body map[string]any) {
			body["probable_causes"].([]any)[0].(map[string]any)["counter_evidence_status"] = "not_checked"
		},
		"abstention with finding": func(body map[string]any) { body["summary"] = abstentionPrefix + " No finding." },
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := acceptInvestigation(investigationFixture(t, edit), target, now, now); err == nil {
				t.Fatal("invalid contract response accepted")
			}
		})
	}
	response := investigationFixture(t, func(body map[string]any) {
		item := body["evidence"].([]any)[0].(map[string]any)
		item["status"], item["reason"] = "unavailable", "Outside retention"
		delete(item, "uri")
	})
	if report, err := acceptInvestigation(response, target, now, now); err != nil || report.Evidence[0].Status != "unavailable" {
		t.Fatalf("contract permits unavailable evidence to resolve by ID: %v, %v", report, err)
	}
	for _, summary := range []string{"The Deployment has the requested number of ready replicas.", abstentionPrefix + " No finding."} {
		response := investigationFixture(t, func(body map[string]any) {
			body["summary"], body["probable_causes"] = summary, []any{}
		})
		report, err := acceptInvestigation(response, target, now, now)
		if err != nil || report.Summary != summary || len(report.Causes) != 0 {
			t.Fatalf("unexpected no-hypothesis mapping: %v, %v", report, err)
		}
	}
	for _, test := range []struct {
		status     int
		code, want string
	}{
		{401, "unauthorized", "sign-in"},
		{403, "forbidden", "not authorized"},
		{403, "model_release_closed", "data release is closed"},
		{503, "provider_unavailable", "could not complete"},
	} {
		response := investigationResponse{test.status, "inv-fixture", fmt.Appendf(nil, `{"code":%q,"message":"private details"}`, test.code)}
		report, err := acceptInvestigation(response, target, now, now)
		if err == nil || !strings.Contains(err.Error(), test.want) || strings.Contains(err.Error(), "private details") || report.InvocationID != "" {
			t.Fatalf("unexpected denial mapping: %v, %v", report, err)
		}
	}
}

type investigationFixtureClient struct {
	binding   investigationBinding
	selection investigationSelection
	run       func(context.Context, investigationBinding) (investigationResponse, error)
}

func (f *investigationFixtureClient) bind(selection investigationSelection) (investigationBinding, bool) {
	return f.binding, selection == f.selection
}

func (f *investigationFixtureClient) investigate(ctx context.Context, _ investigationSelection, binding investigationBinding) (investigationResponse, error) {
	return f.run(ctx, binding)
}

func investigationModel(t *testing.T) (*Model, *investigationFixtureClient) {
	t.Helper()
	m := New(t.Context(), nil, "OK Fleet")
	m.now = func() time.Time { return investigationTime }
	m.loading = false
	m.fleetRows = []fleet.Entry{
		{ID: fleet.ID{Source: "a", Context: "same-context"}},
		{ID: fleet.ID{Source: "b", Context: "same-context"}},
	}
	key := resource.Key{UID: "uid-a", Name: investigationA.Workload, Namespace: investigationA.Namespace}
	m.browser = &resourceView{
		collection: resource.Collection{Kind: resource.Deployments},
		table:      []query.Row{{Object: resource.Object{Key: key}}},
	}
	client := &investigationFixtureClient{
		selection: investigationSelection{fleet: m.activeID(), kind: resource.Deployments, key: key},
		binding:   investigationBinding{target: investigationA, session: "test-current-identity"},
		run: func(context.Context, investigationBinding) (investigationResponse, error) {
			return investigationFixture(t, nil), nil
		},
	}
	t.Cleanup(m.Close)
	return m, client
}

func TestInvestigationPaletteAndReport(t *testing.T) {
	m, client := investigationModel(t)
	m.screen = palette
	m.command.SetValue("investigate")
	if len(m.commands()) != 0 || m.startInvestigation() != nil {
		t.Fatal("an unconfigured installation offered diagnostics")
	}
	m.diagnostics = client
	m.active = 1
	if len(m.commands()) != 0 || m.startInvestigation() != nil {
		t.Fatal("a duplicate selection on another cluster offered diagnostics")
	}
	m.active = 0
	_, command := m.Update(key(tea.KeyEnter))
	if command == nil || !strings.Contains(m.View().Content, "Investigation in progress") {
		t.Fatal("approved command did not start visibly")
	}
	m.Update(command())
	view := m.View().Content
	for _, want := range []string{"CrashLoopBackOff", "lab-a", "Supporting evidence", "Counter-evidence", "observed-state-producer"} {
		if !strings.Contains(view, want) {
			t.Errorf("missing %q in result view", want)
		}
	}
	if strings.Contains(view, "evidence://") {
		t.Error("rendered a private evidence URI")
	}
	client.binding.session = "fixture-next-identity"
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 28})
	if m.investigation != nil || strings.Contains(m.View().Content, "CrashLoopBackOff") {
		t.Fatal("previous session report remained visible")
	}
}

func TestInvestigationCancelAndIgnoreLateResults(t *testing.T) {
	m, client := investigationModel(t)
	m.diagnostics = client
	entered := make(chan struct{})
	observedCancel := make(chan struct{})
	first := investigationFixture(t, nil)
	client.run = func(ctx context.Context, _ investigationBinding) (investigationResponse, error) {
		close(entered)
		select {
		case <-ctx.Done():
			close(observedCancel)
			return first, nil // simulate a backend response racing cancellation
		case <-time.After(time.Second):
			return investigationResponse{}, fmt.Errorf("test cancellation not received")
		}
	}
	cmd := m.startInvestigation()
	replies := make(chan tea.Msg, 1)
	go func() { replies <- cmd() }()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("investigation did not start")
	}
	m.Update(key(tea.KeyEscape))
	select {
	case <-observedCancel:
	case <-time.After(time.Second):
		t.Fatal("cancel did not reach the client context")
	}
	client.run = func(context.Context, investigationBinding) (investigationResponse, error) { return first, nil }
	next := m.startInvestigation()
	select {
	case late := <-replies:
		m.Update(late)
	case <-time.After(time.Second):
		t.Fatal("fixture did not settle")
	}
	if m.investigation == nil || m.investigation.report.InvocationID != "" || !strings.Contains(m.View().Content, "in progress") {
		t.Fatal("late result disturbed the next investigation")
	}
	m.Update(next())
	if m.investigation.report.InvocationID != first.invocationID {
		t.Fatal("current result was discarded")
	}
}

func TestInvestigationWithholdsResultAfterBindingOrDeadlineLoss(t *testing.T) {
	for name, lose := range map[string]func(*Model, *investigationFixtureClient){
		"session changed": func(_ *Model, c *investigationFixtureClient) { c.binding.session = "replacement" },
		"target changed":  func(m *Model, _ *investigationFixtureClient) { m.active = 1 },
		"deadline exceeded": func(m *Model, _ *investigationFixtureClient) {
			expired, cancel := context.WithDeadline(m.ctx, time.Now().Add(-time.Second))
			defer cancel()
			m.investigation.cancel()
			m.investigation.ctx = expired
		},
	} {
		t.Run(name, func(t *testing.T) {
			m, client := investigationModel(t)
			m.diagnostics = client
			reply := m.startInvestigation()()
			lose(m, client)
			m.Update(reply)
			if m.investigation != nil && m.investigation.report.InvocationID != "" {
				t.Fatal("result published after the binding or deadline was lost")
			}
		})
	}
}

func TestInvestigationNarrowViewAndNavigation(t *testing.T) {
	m, client := investigationModel(t)
	if strings.Contains(strings.Join(m.resourceActions(), " "), ":investigate") {
		t.Fatal("unconfigured client advertised an investigation")
	}
	m.diagnostics = client
	if !strings.Contains(strings.Join(m.resourceActions(), " "), ":investigate") {
		t.Fatal("authorized workload view omitted the contextual command")
	}
	response := investigationFixture(t, func(body map[string]any) {
		body["summary"] = abstentionPrefix + " The authorized observations are incomplete."
		body["probable_causes"] = []any{}
		evidence := body["evidence"].([]any)[1].(map[string]any)
		evidence["status"], evidence["reason"] = "partial", "Time window not covered"
	})
	client.run = func(context.Context, investigationBinding) (investigationResponse, error) {
		return response, nil
	}
	m.Update(tea.WindowSizeMsg{Width: 42, Height: 12})
	m.Update(m.startInvestigation()())
	view := m.View().Content
	if !strings.Contains(view, "Abstained") || strings.Contains(view, abstentionPrefix) || !strings.Contains(view, "Esc Back") {
		t.Fatalf("abstention or navigation missing: %s", view)
	}
	m.Update(key(tea.KeyPgDown))
	if m.scroll == 0 {
		t.Fatal("Page Down did not scroll the report")
	}
	m.Update(key(tea.KeyEnd))
	view = m.View().Content
	if !strings.Contains(view, "Time window not covered") || strings.Contains(view, "evidence://") {
		t.Fatal("evidence availability missing or private URI shown")
	}
	m.Update(key(tea.KeyHome))
	if m.scroll != 0 || !strings.Contains(m.View().Content, "Abstained") {
		t.Fatal("Home did not return to summary")
	}
	m.Update(key(tea.KeyEscape))
	if m.screen != dashboard || m.investigation != nil {
		t.Fatal("Escape did not return to workload")
	}
}

func TestInvestigationRequiresExactDeploymentBinding(t *testing.T) {
	for name, change := range map[string]func(*Model, *investigationFixtureClient){
		"same-named service": func(m *Model, c *investigationFixtureClient) {
			m.browser.collection.Kind, c.selection.kind = resource.Services, resource.Services
		},
		"different namespace": func(_ *Model, c *investigationFixtureClient) {
			c.binding.target.Namespace = "other-namespace"
		},
		"different name": func(_ *Model, c *investigationFixtureClient) {
			c.binding.target.Workload = "other-deployment"
		},
	} {
		t.Run(name, func(t *testing.T) {
			m, client := investigationModel(t)
			m.diagnostics = client
			change(m, client)
			m.command.SetValue("investigate")
			if len(m.commands()) != 0 || m.startInvestigation() != nil {
				t.Fatal("an unsupported or mismatched workload offered investigation")
			}
		})
	}
}

func TestInvestigationRejectsOnlyStaleGeneration(t *testing.T) {
	response := investigationFixture(t, nil)
	now := investigationTime.Add(3 * time.Second)
	if _, err := acceptInvestigation(response, investigationA, investigationTime, now); err != nil {
		t.Fatalf("control response was not valid: %v", err)
	}
	if _, err := acceptInvestigation(response, investigationA, now, now); err == nil {
		t.Fatal("accepted a response generated before this investigation")
	}
}

func TestInvestigationRequestHasBoundedDeadline(t *testing.T) {
	m, client := investigationModel(t)
	m.diagnostics = client
	start := time.Now()
	cmd := m.startInvestigation()
	deadline, ok := m.investigation.ctx.Deadline()
	if end := time.Now(); !ok || deadline.Before(start.Add(300*time.Second)) || deadline.After(end.Add(300*time.Second)) {
		t.Fatalf("expected a 300-second bound, got deadline %v (present %t)", deadline, ok)
	}
	m.Close()
	if msg := cmd().(investigationReply); msg.err == nil {
		t.Fatal("closed investigation started work")
	}
}

func TestInvestigationRediscoveryCancelsEvenWhenSelectionSurvives(t *testing.T) {
	m, client := investigationModel(t)
	api, _ := contextServer(t, "fixture-discovery")
	path := filepath.Join(t.TempDir(), "kubeconfig")
	contextSource(t, api, path, "token: fixture-discovery")
	m.app = app.New(fleet.Inputs{Files: []string{path}})
	catalog, err := m.app.Discover(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	entry, _ := catalog.Active()
	m.fleetRows[0], client.selection.fleet = entry, entry.ID
	m.discoverySeq = 1
	m.diagnostics = client
	reply := m.startInvestigation()()
	ctx := m.investigation.ctx
	m.Update(discovered{sequence: 1, catalog: catalog})
	m.Update(reply)
	if m.activeID() != entry.ID || ctx.Err() != context.Canceled || m.investigation != nil {
		t.Fatal("rediscovery did not cancel the retained selection's old investigation")
	}
}

func TestInvestigationControlCCancelsBeforeQuit(t *testing.T) {
	m, client := investigationModel(t)
	m.diagnostics = client
	m.startInvestigation()
	ctx := m.investigation.ctx
	_, command := m.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	if command == nil || ctx.Err() != context.Canceled || m.investigation != nil {
		t.Fatal("Ctrl+C did not cancel before returning the quit command")
	}
}
