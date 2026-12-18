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

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/openkubes/ok-fleet/internal/app"
	"github.com/openkubes/ok-fleet/internal/fleet"
	"github.com/openkubes/ok-fleet/internal/kube"
	"github.com/openkubes/ok-fleet/internal/query"
	"github.com/openkubes/ok-fleet/internal/resource"
)

func key(code rune) tea.KeyPressMsg { return tea.KeyPressMsg{Code: code} }

func TestContextKeysRequireSeparateConfirmation(t *testing.T) {
	var requests atomic.Int32
	api := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		switch {
		case strings.Contains(r.URL.Path, "metrics.k8s.io"):
			w.WriteHeader(404)
		case strings.HasSuffix(r.URL.Path, "/nodes"):
			fmt.Fprint(w, `{"apiVersion":"v1","kind":"NodeList","items":[]}`)
		case strings.HasSuffix(r.URL.Path, "/deployments"):
			fmt.Fprint(w, `{"apiVersion":"apps/v1","kind":"DeploymentList","items":[]}`)
		default:
			fmt.Fprint(w, `{"gitVersion":"v1.37.4"}`)
		}
	}))
	t.Cleanup(api.Close)
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: api.Certificate().Raw})
	path := filepath.Join(t.TempDir(), "test.yaml")
	if err := os.WriteFile(path, fmt.Appendf(nil, `apiVersion: v1
kind: Config
clusters:
- name: c
  cluster: {server: %s, certificate-authority-data: %s}
users:
- name: u
  user: {token: private-fixture-token}
contexts:
- name: edge
  context: {cluster: c, user: u, namespace: ops}
`, api.URL, base64.StdEncoding.EncodeToString(ca)), 0600); err != nil {
		t.Fatal(err)
	}
	m := New(t.Context(), app.New(fleet.Inputs{Files: []string{path}}), "Fixture Fleet")
	t.Cleanup(m.Close)
	m.Update(m.discover()())
	m.Update(tea.WindowSizeMsg{Width: 60, Height: 20})
	m.Update(key('c'))
	m.Update(key('t'))
	if requests.Load() != 0 || m.screen != explorer {
		t.Fatal("confirmation outside review did not stay inert")
	}
	if _, cmd := m.Update(key(tea.KeyEnter)); cmd != nil || m.screen != review {
		t.Fatal("Enter should only open review")
	}
	if _, cmd := m.Update(key(tea.KeyEnter)); cmd != nil || requests.Load() != 0 {
		t.Fatal("a repeated Enter should not approve trust")
	}
	view := ansi.Strip(m.View().Content)
	for _, expected := range []string{"READ ONLY", "edge", "ops", "Static token", "Disconnected", "t Trust & probe"} {
		if !strings.Contains(view, expected) {
			t.Fatalf("review missing %q in %q", expected, view)
		}
	}
	if strings.Contains(view, "private-fixture-token") {
		t.Fatal("review rendered credential material")
	}
	_, late := m.Update(key('t'))
	m.Update(key(tea.KeyEsc))
	m.Update(late())
	if requests.Load() != 0 || m.monitor.Count() != 0 || m.screen != explorer {
		t.Fatal("cancelled review accessed the API or retained a late session")
	}
	m.Update(key(tea.KeyEnter))
	_, connect := m.Update(key('t'))
	_, poll := m.Update(connect())
	m.Update(poll())
	result := ansi.Strip(m.View().Content)
	if requests.Load() != 4 || !strings.Contains(result, "Trusted this session") ||
		!strings.Contains(result, "API responded") || !strings.Contains(result, "v1.37.4") {
		t.Fatalf("unexpected trusted state: %s", result)
	}
	m.Update(key(tea.KeyEsc))
	_, rescan := m.Update(key('r'))
	m.Update(key(tea.KeyEnter))
	if m.screen != explorer || m.monitor.Count() != 0 {
		t.Fatal("rescan exposed an obsolete review or kept session trust")
	}
	m.Update(rescan())
	if requests.Load() != 4 || m.monitor.Count() != 0 {
		t.Fatal("rescan contacted the API or renewed trust")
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
