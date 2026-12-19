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

// Branding: the TUI header reads "OpenKubes OK Fleet"; the product name in the
// CLI help line and the tagline are unchanged.
func TestHeaderBrandAndHelpLine(t *testing.T) {
	if got := headerBrand("OK Fleet"); got != "OpenKubes OK Fleet" {
		t.Fatalf("header brand = %q", got)
	}
	var out strings.Builder
	if err := Run(t.Context(), []string{"--help"}, strings.NewReader(""), &out, "OK Fleet"); err != nil {
		t.Fatal(err)
	}
	if first := strings.SplitN(out.String(), "\n", 2)[0]; first != "OK Fleet · One Terminal. Any Cluster." {
		t.Fatalf("help line = %q", first)
	}
}

func TestGPUMetricsNamespaceFlagIsValidated(t *testing.T) {
	var out strings.Builder
	for _, bad := range [][]string{{"--gpu-metrics-namespace", "Bad_NS"}, {"--gpu-metrics-namespace", ""}, {"--gpu-metrics-namespace", "a/b"}} {
		if err := Run(t.Context(), bad, strings.NewReader(""), &out, "OK Fleet"); err == nil {
			t.Fatalf("%v must be rejected", bad)
		}
	}
	out.Reset()
	if err := Run(t.Context(), []string{"--help"}, strings.NewReader(""), &out, "OK Fleet"); err != nil || !strings.Contains(out.String(), "--gpu-metrics-namespace NS") {
		t.Fatalf("help: %v\n%s", err, out.String())
	}
}
