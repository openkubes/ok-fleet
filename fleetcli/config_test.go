package fleetcli

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestConfigCommandsAndOfflineValidation(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	store := filepath.Join(dir, "override.yaml")
	var connections atomic.Int32
	api := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		connections.Add(1)
		w.WriteHeader(500)
	}))
	t.Cleanup(api.Close)
	// Local CLI validation constructs a client but does not perform HTTPS reads.
	kubeconfig := filepath.Join(dir, "test.yaml")
	body := "apiVersion: v1\nkind: Config\nclusters:\n- name: c\n  cluster: {server: " + api.URL +
		"}\nusers:\n- name: u\n  user: {token: private-fixture-token}\ncontexts:\n- name: selected\n  context: {cluster: c, user: u}\ncurrent-context: selected\n"
	if err := os.WriteFile(kubeconfig, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	runCommand := func(args ...string) (string, error) {
		t.Helper()
		var out bytes.Buffer
		err := Run(t.Context(), append([]string{"--config", store, "config"}, args...), strings.NewReader(""), &out, "")
		return out.String(), err
	}
	for _, args := range [][]string{{"init"}, {"add", "--active", "--auto-connect", "--context", "selected", "edge", kubeconfig}} {
		if _, err := runCommand(args...); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := runCommand("init"); err == nil {
		t.Fatal("init allowed overwrite")
	}
	if out, err := runCommand("list"); err != nil || !strings.Contains(out, "Default active edge") ||
		!strings.Contains(out, "selected\tauto-connect=true") || strings.Contains(out, "private-fixture-token") {
		t.Fatalf("list = %q, %v", out, err)
	}
	if out, err := runCommand("validate"); err != nil || !strings.Contains(out, "Valid fleet configuration") {
		t.Fatalf("validate = %q, %v", out, err)
	}
	if _, err := runCommand("add", "--context", "missing", "bad", kubeconfig); err != nil {
		t.Fatal(err)
	}
	if out, err := runCommand("validate"); err == nil || !strings.Contains(out, "Selected context is absent") {
		t.Fatalf("unresolved profile was accepted: %q, %v", out, err)
	}
	if _, err := runCommand("remove", "edge"); err != nil {
		t.Fatal(err)
	}
	if out, err := runCommand("list"); err != nil || strings.Contains(out, "Default active") {
		t.Fatalf("remove retained the active alias: %q, %v", out, err)
	}
	if got, err := os.ReadFile(store); err != nil || bytes.Contains(got, []byte("private-fixture-token")) {
		t.Fatalf("fleet file duplicated credentials or was unreadable: %v", err)
	}
	if got, err := os.ReadFile(kubeconfig); err != nil || string(got) != body || connections.Load() != 0 {
		t.Fatalf("mutated kubeconfig or read from transport: %v, %d", err, connections.Load())
	}
	if _, err := os.Stat(filepath.Join(dir, ".config/okf/config.yaml")); !os.IsNotExist(err) {
		t.Fatal("explicit override touched the default config path")
	}
}
