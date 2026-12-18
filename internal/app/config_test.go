package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openkubes/ok-fleet/internal/config"
	"github.com/openkubes/ok-fleet/internal/fleet"
)

func TestFleetConfigurationKeepsShellPrecedenceAndIsolation(t *testing.T) {
	dir := t.TempDir()
	body := `apiVersion: v1
kind: Config
clusters:
- name: c
  cluster: {server: https://127.0.0.1:1}
users:
- name: u
  user: {token: fixture}
contexts:
- name: shared
  context: {cluster: c, user: u}
current-context: shared
`
	for _, name := range []string{"shell", "infra", "auto", "manual"} {
		if err := os.WriteFile(filepath.Join(dir, name+".yaml"), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	store, err := config.NewStore(filepath.Join(dir, "fleet.yaml"), dir)
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{Version: config.Version, Active: "ok-infra", Clusters: []config.Cluster{
		{Name: "ok-infra", Kubeconfig: "infra.yaml"}, {Name: "auto", Kubeconfig: "auto.yaml", AutoConnect: true},
		{Name: "manual", Kubeconfig: "manual.yaml"},
	}}
	if err := store.Init(cfg); err != nil {
		t.Fatal(err)
	}
	input := fleet.Inputs{Files: []string{filepath.Join(dir, "shell.yaml")}}
	for _, tc := range []struct {
		preferShell bool
		want        string
	}{{true, "shell.yaml"}, {false, "infra.yaml"}} {
		catalog, err := NewWithConfig(input, store, true, tc.preferShell).Discover(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		target, note := catalog.Active()
		if filepath.Base(target.ID.Source) != tc.want || note != "" {
			t.Fatalf("active was %+v, %q, want %s", target.ID, note, tc.want)
		}
		targets := catalog.ConfiguredTargets()
		if len(targets) != 3 || targets[0].AutoConnect || !targets[1].AutoConnect ||
			targets[1].Entry.ID.Context != target.ID.Context || targets[1].Entry.ID == target.ID {
			t.Fatalf("named and shell identities were conflated: %+v", targets)
		}
	}
	if err := store.Update(func(c *config.Config) error { c.Active = ""; return nil }); err != nil {
		t.Fatal(err)
	}
	catalog, err := NewWithConfig(input, store, true, false).Discover(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if target, _ := catalog.Active(); target.DisplayName() != "auto" {
		t.Fatalf("first auto-connect target not selected: %+v", target)
	}
	if err := store.Update(func(c *config.Config) error { c.Clusters[1].AutoConnect = false; return nil }); err != nil {
		t.Fatal(err)
	}
	catalog, err = NewWithConfig(input, store, true, false).Discover(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if target, note := catalog.Active(); target.ID != (fleet.ID{}) || !strings.Contains(note, "No active fleet target") {
		t.Fatalf("manual fleet auto-selected a target: %+v, %q", target, note)
	}
}
