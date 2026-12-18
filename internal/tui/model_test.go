package tui

import (
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/openkubes/ok-fleet/internal/app"
	"github.com/openkubes/ok-fleet/internal/fleet"
	"github.com/openkubes/ok-fleet/internal/kube"
	"github.com/openkubes/ok-fleet/internal/metrics"
	"github.com/openkubes/ok-fleet/internal/query"
	"github.com/openkubes/ok-fleet/internal/resource"
)

func key(code rune) tea.KeyPressMsg { return tea.KeyPressMsg{Code: code} }

func contextServer(t *testing.T, token string) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var requests atomic.Int32
	api := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer "+token {
			t.Error("fixture received the wrong method or account")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch {
		case strings.Contains(r.URL.Path, "metrics.k8s.io"):
			w.WriteHeader(http.StatusNotFound)
		case strings.HasSuffix(r.URL.Path, "/pods"):
			fmt.Fprint(w, `{"apiVersion":"v1","kind":"PodList","items":[]}`)
		case strings.HasSuffix(r.URL.Path, "/nodes"):
			fmt.Fprint(w, `{"apiVersion":"v1","kind":"NodeList","items":[]}`)
		case strings.HasSuffix(r.URL.Path, "/deployments"):
			fmt.Fprint(w, `{"apiVersion":"apps/v1","kind":"DeploymentList","items":[]}`)
		case r.URL.Path == "/version":
			fmt.Fprint(w, `{"gitVersion":"v1.37.4"}`)
		default:
			t.Errorf("unexpected route %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(api.Close)
	return api, &requests
}

func contextSource(t *testing.T, api *httptest.Server, path, auth string) []byte {
	t.Helper()
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: api.Certificate().Raw})
	body := fmt.Appendf(nil, `apiVersion: v1
kind: Config
clusters:
- name: c
  cluster: {server: %s, certificate-authority-data: %s}
users:
- name: u
  user: {%s}
contexts:
- name: edge
  context: {cluster: c, user: u, namespace: ops}
current-context: edge
`, api.URL, base64.StdEncoding.EncodeToString(ca), auth)
	if err := os.WriteFile(path, body, 0600); err != nil {
		t.Fatal(err)
	}
	return body
}

func TestCurrentContextConnectsAndEnterSwitchesDuplicates(t *testing.T) {
	current, currentCalls := contextServer(t, "private-current")
	other, otherCalls := contextServer(t, "private-other")
	loose, looseCalls := contextServer(t, "private-loose")
	dir, discovery := t.TempDir(), t.TempDir()
	currentPath, otherPath := filepath.Join(dir, "z-current.yaml"), filepath.Join(dir, "a-other.yaml")
	loosePath := filepath.Join(discovery, "loose.yaml")
	baseline := map[string][]byte{
		currentPath: contextSource(t, current, currentPath, "token: private-current"),
		otherPath:   contextSource(t, other, otherPath, "token: private-other"),
		loosePath:   contextSource(t, loose, loosePath, "token: private-loose"),
	}
	m := New(t.Context(), app.New(fleet.Inputs{
		Files: []string{currentPath, otherPath}, Directories: []string{discovery},
	}), "Fixture Fleet")
	t.Cleanup(m.Close)
	_, connect := m.Update(m.discover()())
	if connect == nil || filepath.Base(m.activeID().Source) != "z-current.yaml" || m.current != m.activeID() {
		t.Fatal("startup did not choose the first configured source")
	}
	_, poll := m.Update(connect())
	if poll == nil || currentCalls.Load()+otherCalls.Load()+looseCalls.Load() != 0 {
		t.Fatal("client setup made a request or failed to schedule the current context")
	}
	batch, ok := poll().(tea.BatchMsg)
	if !ok || m.browser == nil || m.browser.collection.Kind != resource.Pods {
		t.Fatal("startup did not schedule the Pod list alongside fleet health")
	}
	for _, work := range batch {
		m.Update(work())
	}
	if currentCalls.Load() != 5 || otherCalls.Load()+looseCalls.Load() != 0 {
		t.Fatal("startup should check only the configured current context")
	}
	m.Update(tea.WindowSizeMsg{Width: 105, Height: 25})
	m.Update(key('c'))
	// Select the other duplicate by its visible file and press Enter once.
	for i, entry := range m.rows {
		if filepath.Base(entry.ID.Source) == "a-other.yaml" {
			m.selected = i
		}
	}
	view := ansi.Strip(m.View().Content)
	for _, want := range []string{"Context explorer", "a-other.yaml", "z-current.yaml", "Same context name", "Enter Connect"} {
		if !strings.Contains(view, want) {
			t.Fatalf("context explorer missing %q in %q", want, view)
		}
	}
	if strings.Contains(view, "private-") {
		t.Fatal("context explorer rendered credential material")
	}
	_, cmd := m.Update(key('t'))
	if cmd != nil || m.screen != explorer || otherCalls.Load() != 0 {
		t.Fatal("the removed confirmation key affected context selection")
	}
	_, connect = m.Update(key(tea.KeyEnter))
	if connect == nil || m.screen != dashboard || filepath.Base(m.activeID().Source) != "a-other.yaml" {
		t.Fatal("one Enter should switch to the exact selected source")
	}
	_, poll = m.Update(connect())
	m.Update(poll())
	if currentCalls.Load() != 5 || otherCalls.Load() != 4 || looseCalls.Load() != 0 {
		t.Fatal("switching contacted an unrelated source or used the wrong context")
	}
	result := ansi.Strip(m.View().Content)
	if !strings.Contains(result, "API responded") || !strings.Contains(result, "Target  c · edge@a-other.yaml") {
		t.Fatalf("unexpected selected target health: %s", result)
	}
	m.Update(key('c'))
	_, rescan := m.Update(key('r'))
	if _, cmd := m.Update(key(tea.KeyEnter)); cmd != nil || m.monitor.Count() != 0 {
		t.Fatal("rescan retained a stale session or allowed a stale selection")
	}
	_, connect = m.Update(rescan())
	_, poll = m.Update(connect())
	m.Update(poll())
	if currentCalls.Load() != 9 || otherCalls.Load() != 4 || looseCalls.Load() != 0 {
		t.Fatal("rescan should reconnect only to the configured current context")
	}
	for path, want := range baseline {
		body, err := os.ReadFile(path)
		info, statErr := os.Stat(path)
		if err != nil || statErr != nil || string(body) != string(want) || info.Mode().Perm() != 0600 {
			t.Fatalf("source changed: %s", path)
		}
	}
}

func TestStartupBlocksUnsupportedAuthAndDirectoryDiscovery(t *testing.T) {
	api, calls := contextServer(t, "fixture")
	dir := t.TempDir()
	blocked := filepath.Join(dir, "exec.yaml")
	contextSource(t, api, blocked, "exec: {command: /no-such-ok-fleet-fixture-plugin}")
	selectable := filepath.Join(dir, "static.yaml")
	contextSource(t, api, selectable, "token: fixture")

	for _, tc := range []struct {
		name  string
		files []string
		want  string
	}{
		{name: "unsupported current context", files: []string{blocked, selectable}, want: "Credential plugins"},
		{name: "directory-only discovery", want: "No current context declared"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := New(t.Context(), app.New(fleet.Inputs{Files: tc.files, Directories: []string{dir}}), "Fixture Fleet")
			defer m.Close()
			_, cmd := m.Update(m.discover()())
			if cmd != nil || calls.Load() != 0 || !strings.Contains(ansi.Strip(m.View().Content), tc.want) {
				t.Fatalf("unexpected startup: %s", ansi.Strip(m.View().Content))
			}
		})
	}
}
func TestTerminalSanitization(t *testing.T) {
	input := "name\x1b[2J\x1b]0;title\x07\n\r\u202e\x00tail"
	if got := safe(input); got != "nametail" {
		t.Fatalf("unsafe terminal representation: %q", got)
	}
}

func TestResourceRefreshKeepsIdentityAndDiscardsOldReply(t *testing.T) {
	m := New(t.Context(), nil, "Fixture fleet")
	e := fleet.Entry{ID: fleet.ID{Source: "/fixture", Context: "context"}}
	m.fleetRows = []fleet.Entry{e}
	m.browser = &resourceView{
		collection: resource.Collection{Kind: resource.Pods},
		inventory: kube.Inventory{Objects: []resource.Object{
			{Key: resource.Key{UID: "uid-a", Name: "demo", Namespace: "ops"}},
			{Key: resource.Key{UID: "uid-b", Name: "worker", Namespace: "ops"}},
		}},
		selected: 1,
	}
	m.rebuildTable()
	m.browser.selected = 1
	m.resourceSeq = 2
	old := resourceReply{seq: 1, target: e.ID, inventory: kube.Inventory{State: kube.Forbidden}}
	m.applyResource(old)
	if len(m.browser.inventory.Objects) != 2 {
		t.Fatal("late result replaced a newer view")
	}
	next := resourceReply{seq: 2, target: e.ID, inventory: kube.Inventory{State: kube.Responded, Objects: []resource.Object{
		{Key: resource.Key{UID: "uid-b", Name: "worker", Namespace: "ops"}},
		{Key: resource.Key{UID: "uid-a", Name: "demo", Namespace: "ops"}},
	}}}
	m.applyResource(next)
	if m.browser.table[m.browser.selected].UID != "uid-b" {
		t.Fatal("refresh did not preserve the selected UID")
	}
}

func TestNarrowTableKeepsNameWhileColumnsScroll(t *testing.T) {
	columns := []tableColumn{{query.Namespace, "NS", 8}, {query.Name, "NAME", 12},
		{query.CPU, "CPU", 8}, {query.Memory, "MEM", 8}, {query.MemByLimit, "%M/L", 8}}
	first, more := visibleColumns(columns, 34, 0)
	if !more || len(first) != 3 || first[0].id != query.Name || first[1].id != query.Namespace {
		t.Fatalf("unexpected initial viewport: %+v", first)
	}
	last, more := visibleColumns(columns, 34, 3)
	if more || len(last) != 2 || last[0].id != query.Name || last[1].id != query.MemByLimit {
		t.Fatalf("name or final metric column lost after scrolling: %+v", last)
	}
}

func TestNamespaceSelectionAndScopePerContext(t *testing.T) {
	m := New(t.Context(), nil, "Fixture fleet")
	first := fleet.Entry{ID: fleet.ID{Source: "/west", Context: "shared"}, Namespace: "ops"}
	second := fleet.Entry{ID: fleet.ID{Source: "/east", Context: "shared"}, Namespace: "data"}
	m.loading, m.fleetRows = false, []fleet.Entry{first, second}
	m.openResource(resource.Collection{Kind: resource.Pods})
	if m.browser.scope.Namespace != "ops" {
		t.Fatal("initial scope should come from kubeconfig")
	}
	p := &namespacePicker{target: first.ID, cancel: func() {}, loading: true}
	m.namespacePicker, m.screen = p, namespaces
	reply := namespacesLoaded{picker: p, inventory: kube.Inventory{State: kube.Responded, Objects: []resource.Object{
		{Key: resource.Key{Name: "ops"}}, {Key: resource.Key{Name: "kube-system"}}, {Key: resource.Key{Name: "kube-public"}},
	}}}
	m.applyNamespaces(reply)
	p.input.SetValue("system")
	p.selected = 0
	if got := p.choices(); len(got) != 1 || got[0].name != "kube-system" {
		t.Fatalf("unexpected namespace search: %#v", got)
	}
	m.namespaceKey(key(tea.KeyEnter))
	for _, kind := range []resource.Kind{resource.Services, resource.Nodes, resource.Ingresses} {
		m.openResource(resource.Collection{Kind: kind})
		if m.browser.scope.Namespace != "kube-system" {
			t.Fatalf("selected namespace lost in %s", kind)
		}
	}
	m.applyNamespaces(reply)
	if m.namespacePicker != nil {
		t.Fatal("late namespace reply affected the resource view")
	}
	m.selectID(second.ID)
	m.setDefaultScope()
	if m.browser.scope.Namespace != "data" {
		t.Fatal("namespace leaked from the other file identity")
	}
	m.selectID(first.ID)
	m.setDefaultScope()
	if m.browser.scope.Namespace != "kube-system" {
		t.Fatal("manual scope did not survive context switching")
	}

	p = &namespacePicker{target: first.ID, cancel: func() {}, inventory: kube.Inventory{State: kube.Forbidden}}
	m.namespacePicker, m.screen = p, namespaces
	p.input.SetValue("known-namespace")
	if got := p.choices(); len(got) != 1 || got[0].name != "known-namespace" {
		t.Fatalf("RBAC fallback could not select known namespace: %#v", got)
	}
	m.openResource(resource.Collection{Kind: resource.Nodes})
	p.input.SetValue("")
	m.namespaceKey(key(tea.KeyEnter))
	if m.browser.collection.Kind != resource.Pods || m.browser.scope.Namespace != "" || m.selectedScope().Namespace != "" {
		t.Fatalf("All Namespaces from Nodes did not open a cluster-wide Pod list: %v, %q",
			m.browser.collection.Kind, m.browser.scope.Namespace)
	}
}

func TestAdaptiveColumnsAndUnroundedUtilization(t *testing.T) {
	m := New(t.Context(), nil, "Fixture fleet")
	m.SetUtilizationThresholds(90, 100)
	long := "inventory-indexer-blue-canary-1234567890"
	m.browser = &resourceView{
		collection: resource.Collection{Kind: resource.Pods}, scope: resource.Scope{Namespace: "kube-system"},
		table: []query.Row{{Object: resource.Object{Key: resource.Key{Name: long}}}},
	}
	for _, width := range []int{45, 54, 100, 145} {
		cols, _ := visibleColumns(m.tableColumns(width), width, 0)
		if width == 145 && cols[0].width < len(long) {
			t.Fatal("wide layout unnecessarily truncates the longest pod name")
		}
		count := 0
		for _, col := range cols {
			if requiredRatio(col.id) {
				count++
			}
		}
		if count != 4 {
			t.Fatalf("%d ratio columns visible at width %d: %+v", count, width, cols)
		}
	}
	for _, tc := range []struct {
		raw  string
		want resource.Condition
	}{{"89.99", resource.Healthy}, {"90", resource.Degraded}, {"100", resource.Failed}} {
		_, got := m.utilization(metrics.Quantity(tc.raw, metrics.Missing))
		if got != tc.want {
			t.Fatalf("threshold for %s = %v, want %v", tc.raw, got, tc.want)
		}
	}
	stale := metrics.Quantity("110", metrics.Missing)
	stale.State = metrics.Stale
	if text, condition := m.utilization(stale); text != "~110%" || condition != resource.Neutral {
		t.Fatalf("stale ratio used the current threshold: %q, %v", text, condition)
	}
}

func TestSharedAgeAndUtilizationBar(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		age   time.Duration
		label string
	}{
		{42 * time.Second, "42s"},
		{15*time.Minute + 22*time.Second, "15m 22s"},
		{8*time.Hour + 15*time.Minute, "8h 15m"},
		{180*24*time.Hour + 4*time.Hour, "180d 4h"},
	} {
		if got := age(now, now.Add(-tc.age)); got != tc.label {
			t.Fatalf("age %v rendered as %q", tc.age, got)
		}
	}
	m := New(t.Context(), nil, "Fixture fleet")
	bar := utilizationBar{"CPU", "cores allocatable", metrics.Quantity("3.74", metrics.Missing),
		metrics.Quantity("2", metrics.Unset), metrics.Value.Cores, false}
	for _, width := range []int{20, 42, 100} {
		lines := m.bar(bar, width)
		if !strings.Contains(ansi.Strip(lines[0]), "187%!!") || !strings.Contains(ansi.Strip(lines[1]), "3.74 / 2 cores") {
			t.Fatalf("utilization or units disappeared at width %d: %v", width, lines)
		}
	}
	m.SetASCII(true)
	if line := ansi.Strip(m.bar(bar, 60)[0]); !strings.Contains(line, "[#####") || strings.ContainsAny(line, "█░") {
		t.Fatalf("ASCII mode got %q", line)
	}
	for _, tc := range []struct {
		used, total metrics.Value
		want        string
	}{
		{metrics.Value{State: metrics.Partial}, bar.Total, "partial"},
		{metrics.Value{State: metrics.Stale}, bar.Total, "stale"},
		{metrics.Value{State: metrics.Missing}, bar.Total, "N/A"},
		{bar.Used, metrics.Value{State: metrics.Unset}, "unset"},
	} {
		bar.Used, bar.Total = tc.used, tc.total
		if line := ansi.Strip(m.bar(bar, 60)[0]); !strings.Contains(line, tc.want) || strings.Contains(line, "[") {
			t.Fatalf("bar misrepresented %q: %q", tc.want, line)
		}
	}
}
