package fleetcli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestDefaultSources(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("KUBECONFIG", "")
	want := []string{filepath.Join(home, ".kube", "config")}
	if got := defaultSources(); !slices.Equal(got, want) {
		t.Fatalf("default sources = %v, want %v", got, want)
	}
	first, second := filepath.Join(home, "z.yaml"), filepath.Join(home, "a.yaml")
	t.Setenv("KUBECONFIG", strings.Join([]string{first, "", second}, string(os.PathListSeparator)))
	if got := defaultSources(); !slices.Equal(got, []string{first, second}) {
		t.Fatalf("KUBECONFIG order = %v", got)
	}
}
