package config

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestStrictFleetYAML(t *testing.T) {
	valid := "version: 1\nactive: ok-ai\nclusters:\n- name: ok-ai\n  kubeconfig: ../refs/ok-ai.yaml\n  context: default\n  autoConnect: true\n"
	c, err := Decode([]byte(valid))
	if err != nil || len(c.Clusters) != 1 || !c.Clusters[0].AutoConnect || c.Active != "ok-ai" {
		t.Fatalf("valid configuration: %+v, %v", c, err)
	}
	for name, fixture := range map[string]string{
		"unknown version": strings.Replace(valid, "version: 1", "version: 2", 1),
		"unknown key":     valid + "  token: secret-value\n",
		"multiple docs":   valid + "---\nversion: 1\n",
		"repeated field":  valid + "  context: elsewhere\n",
		"repeated name":   valid + "- name: ok-ai\n  kubeconfig: other\n",
		"unknown active":  strings.Replace(valid, "active: ok-ai", "active: wrong", 1),
		"remote path":     strings.Replace(valid, "../refs/ok-ai.yaml", "https://127.0.0.1/config", 1),
		"too large":       strings.Repeat("x", maxBytes+1),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := Decode([]byte(fixture)); err == nil || strings.Contains(err.Error(), "secret-value") {
				t.Fatalf("unexpected validation result: %v", err)
			}
		})
	}
}

func TestStoreProtectsExistingFilesAndSerializesEdits(t *testing.T) {
	home := t.TempDir()
	store, err := NewStore("", home)
	if err != nil || store.Path != filepath.Join(home, ".config/okf/config.yaml") {
		t.Fatalf("default path = %q, %v", store.Path, err)
	}
	if _, err := store.Load(); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing file: %v", err)
	}
	if err := store.Init(Config{Version: Version}); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(store.Path); err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("config permissions: %v %v", info, err)
	}
	if err := store.Init(Config{Version: Version}); err == nil {
		t.Fatal("init overwrote an existing file")
	}
	edit := func(c *Config) error {
		c.Clusters = append(c.Clusters, Cluster{Name: "edge", Kubeconfig: "refs/edge.yaml"})
		return nil
	}
	lock, err := openRegular(store.Path+".lock", unix.O_RDWR|unix.O_CREAT)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	if err := store.Update(edit); err == nil {
		t.Fatal("concurrent edit bypassed the lock")
	}
	lock.Close()
	if err := store.Update(edit); err != nil {
		t.Fatal(err)
	}
	if c, err := store.Load(); err != nil || len(c.Clusters) != 1 || c.Clusters[0].Name != "edge" {
		t.Fatalf("updated config: %+v %v", c, err)
	}
	for path, want := range map[string]string{
		"refs/edge.yaml": filepath.Join(filepath.Dir(store.Path), "refs", "edge.yaml"),
		"~/.kube/edge":   filepath.Join(home, ".kube", "edge"),
	} {
		if got, err := store.Resolve(path); err != nil || got != want {
			t.Fatalf("resolve %q = %q, %v; want %q", path, got, err, want)
		}
	}
	body := []byte("apiVersion: v1\nkind: Config\ncurrent-context: own\nusers: []\n")
	kubeconfig := filepath.Join(home, "kubeconfig")
	if err := os.WriteFile(kubeconfig, body, 0600); err != nil {
		t.Fatal(err)
	}
	override, _ := NewStore(kubeconfig, home)
	if err := override.Update(edit); err == nil {
		t.Fatal("kubeconfig was accepted as an editable fleet file")
	}
	link := filepath.Join(home, "linked")
	if err := os.Symlink(store.Path, link); err != nil {
		t.Fatal(err)
	}
	linked, _ := NewStore(link, home)
	if _, err := linked.Load(); err == nil {
		t.Fatal("symlink accepted")
	}
	if got, err := os.ReadFile(kubeconfig); err != nil || !bytes.Equal(got, body) {
		t.Fatalf("kubeconfig was changed: %v", err)
	}
}
