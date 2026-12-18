package tui

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/openkubes/ok-fleet/internal/app"
	"github.com/openkubes/ok-fleet/internal/fleet"
	"github.com/openkubes/ok-fleet/internal/resource"
)

func TestFleetHealthIgnoresExplorerNamespace(t *testing.T) {
	var clusterLists, emptyLists, certLists atomic.Int32
	api := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer fleet-fixture" {
			t.Errorf("unexpected method or account on %s", r.URL)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/version":
			fmt.Fprint(w, `{"gitVersion":"v1.37.4"}`)
		case "/api/v1/nodes":
			fmt.Fprint(w, `{"apiVersion":"v1","kind":"NodeList","items":[{"metadata":{"uid":"n1","name":"worker"},"status":{"conditions":[{"type":"Ready","status":"True"}]}}]}`)
		case "/api/v1/namespaces/ops/pods":
			fmt.Fprint(w, `{"apiVersion":"v1","kind":"PodList","items":[]}`)
		case "/api/v1/namespaces":
			fmt.Fprint(w, `{"apiVersion":"v1","kind":"NamespaceList","items":[{"metadata":{"uid":"ns1","name":"ops"}},{"metadata":{"uid":"ns2","name":"cert-manager"}}]}`)
		case "/apis/apps/v1/deployments", "/apis/apps/v1/namespaces/cert-manager/deployments":
			if r.URL.Path == "/apis/apps/v1/deployments" {
				clusterLists.Add(1)
			} else {
				certLists.Add(1)
			}
			fmt.Fprint(w, `{"apiVersion":"apps/v1","kind":"DeploymentList","items":[
			    {"metadata":{"uid":"d1","name":"cert-manager","namespace":"cert-manager","generation":1},"spec":{"replicas":1},"status":{"observedGeneration":1,"availableReplicas":1}},
			    {"metadata":{"uid":"d2","name":"cainjector","namespace":"cert-manager","generation":1},"spec":{"replicas":1},"status":{"observedGeneration":1,"availableReplicas":1}},
			    {"metadata":{"uid":"d3","name":"webhook","namespace":"cert-manager","generation":1},"spec":{"replicas":1},"status":{"observedGeneration":1,"availableReplicas":1}}
			]}`)
		case "/apis/apps/v1/namespaces/ops/deployments":
			emptyLists.Add(1)
			fmt.Fprint(w, `{"apiVersion":"apps/v1","kind":"DeploymentList","items":[]}`)
		case "/apis/metrics.k8s.io/v1beta1/nodes":
			w.WriteHeader(http.StatusNotFound)
		default:
			t.Errorf("unexpected route %s", r.URL)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(api.Close)
	path := filepath.Join(t.TempDir(), "kubeconfig.yaml")
	contextSource(t, api, path, "token: fleet-fixture")
	m := New(t.Context(), app.New(fleet.Inputs{Files: []string{path}}), "Fixture Fleet")
	m.now = func() time.Time { return time.Unix(1000, 0) }
	t.Cleanup(m.Close)

	var deliver func(tea.Cmd)
	deliver = func(cmd tea.Cmd) {
		if cmd == nil {
			t.Fatal("expected a command")
		}
		switch msg := cmd().(type) {
		case tea.BatchMsg:
			for _, child := range msg {
				deliver(child)
			}
		default:
			m.Update(msg)
		}
	}
	assertHealth := func(stage string) {
		t.Helper()
		status, ok := m.monitor.Status(m.activeID())
		if !ok || status.Latest.Health(m.now()) != app.Healthy || status.Latest.Coverage(m.now()) != app.CoverageComplete || status.Latest.Summary.Deployments.Good != 3 {
			t.Errorf("%s: health = %s, coverage = %s, deployment evidence = %+v", stage, status.Latest.Health(m.now()), status.Latest.Coverage(m.now()), status.Latest.Summary.Deployments)
		}
	}

	_, connect := m.Update(m.discover()())
	_, startup := m.Update(connect())
	deliver(startup)
	assertHealth("startup in empty namespace")

	deliver(m.openResource(resource.Collection{Kind: resource.Deployments}))
	if m.browser.scope.Namespace != "ops" || len(m.browser.table) != 0 {
		t.Fatal("startup namespace should have an empty Deployment list")
	}
	deliver(m.openNamespacePicker())
	for i, choice := range m.namespacePicker.choices() {
		if choice.name == "cert-manager" {
			m.namespacePicker.selected = i
			break
		}
	}
	deliver(m.namespaceKey(key(tea.KeyEnter)))
	if m.browser.scope.Namespace != "cert-manager" || len(m.browser.table) != 3 {
		t.Fatal("namespace navigation should show three available Deployments")
	}
	assertHealth("after namespace navigation")

	m.monitor.Retry(m.activeID(), m.now())
	deliver(m.schedule())
	assertHealth("after refreshing fleet health")
	detail := strings.Join(m.detailBody(110, m.now()), "\n")
	for _, want := range []string{"Scope    Cluster-wide", "Connection  API responded", "Health      Healthy",
		"Coverage    Complete", "Deployments  ·  3/3 available"} {
		if !strings.Contains(detail, want) {
			t.Errorf("health detail missing %q in %s", want, detail)
		}
	}
	if clusterLists.Load() != 2 || emptyLists.Load() != 1 || certLists.Load() != 1 {
		t.Errorf("requests: all-namespaces %d, empty namespace %d, cert-manager %d", clusterLists.Load(), emptyLists.Load(), certLists.Load())
	}
}
