package tui

import (
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/openkubes/ok-fleet/internal/app"
	"github.com/openkubes/ok-fleet/internal/fleet"
	"github.com/openkubes/ok-fleet/internal/topology"
)

// Regression (Gate B): quitting with q directly from live topology must not
// panic in Model.Close, and must stop the LiveSource — every watch the source
// opened is released and its update channel is closed.
func TestQuitFromLiveTopologyStopsLiveSource(t *testing.T) {
	var watches atomic.Int64
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/version" {
			json.NewEncoder(w).Encode(map[string]any{"gitVersion": "v1.34.1"})
			return
		}
		if r.URL.Query().Get("watch") == "true" {
			watches.Add(1)
			defer watches.Add(-1)
			w.WriteHeader(http.StatusOK)
			w.(http.Flusher).Flush()
			<-r.Context().Done() // hold the watch open until the client hangs up
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"metadata": map[string]any{"resourceVersion": "1"}, "items": []any{}})
	}))
	t.Cleanup(srv.Close)

	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	src, err := topology.NewLiveSource([]topology.Target{{
		ID:       fleet.ID{Source: "fixture", Context: "live"},
		Name:     "live",
		Material: fleet.Material{Server: srv.URL, Namespace: "default", Token: "t", CA: ca},
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(src.Stop) // idempotent; releases watches even if the test fails early

	m := New(t.Context(), app.New(fleet.Inputs{}), "Fixture Fleet")
	m.enterLiveTopology(src)
	waitFor(t, "live watches to open", func() bool { return watches.Load() > 0 })

	_, cmd := m.Update(key('q'))
	if cmd == nil {
		t.Fatal("q on live topology did not quit")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Fatal("q on live topology did not return tea.Quit")
	}

	m.Close() // panicked before the fix: nil fixture source in live mode
	if m.topo != nil {
		t.Fatal("Close left topology state behind")
	}
	if _, open := <-src.Updates(); open {
		t.Fatal("LiveSource updates still open after Close — source not stopped")
	}
	waitFor(t, "live watches to close", func() bool { return watches.Load() == 0 })
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
