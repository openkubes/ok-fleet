package fleet

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func writeFixture(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
}

func configuration(host, auth, contexts string) string {
	return fmt.Sprintf(`apiVersion: v1
kind: Config
clusters:
- name: c
  cluster:
    server: %s
users:
- name: u
  user:
%s
contexts:
%s
current-context: elsewhere
`, host, auth, contexts)
}

const shared = "- name: shared\n  context: {cluster: c, user: u, namespace: ops}"

func TestScanSeparateFilesAndStableSearch(t *testing.T) {
	dir := t.TempDir()
	first, second := filepath.Join(dir, "a.yaml"), filepath.Join(dir, "b.yaml")
	writeFixture(t, first, configuration("https://alpha.invalid", "    token: value-a", shared))
	writeFixture(t, second, configuration("https://bravo.invalid", "    token: value-b", shared))
	var many strings.Builder
	for i := range 100 {
		fmt.Fprintf(&many, "- name: fleet-%03d\n  context: {cluster: c, user: u}\n", i)
	}
	writeFixture(t, filepath.Join(dir, "many.yaml"), configuration("https://fleet.invalid", "    token: value", many.String()))
	writeFixture(t, filepath.Join(dir, "bad.yaml"), "private-marker: [")
	if err := os.Symlink(first, filepath.Join(dir, "same.yaml")); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "kubeconfig")
	writeFixture(t, outside, configuration("https://outside.invalid", "    token: outside", shared))
	if err := os.Symlink(outside, filepath.Join(dir, "escape.yaml")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "nested"), 0700); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, filepath.Join(dir, "nested", "config"), "never scanned")

	got, err := Scan(context.Background(), Inputs{
		Files: []string{first}, Directories: []string{dir},
		Aliases: []Alias{{Name: "east-zone", File: second, Context: "shared"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	all := got.Search("")
	if len(all) != 102 {
		t.Fatalf("retained %d contexts, want 102", len(all))
	}
	// The two exact context-name matches rank first (score 4). Additional
	// subsequence matches may appear when the temp directory path incidentally
	// contains the query as a subsequence (e.g. macOS /private/var/folders/…),
	// so assert on the ranked duplicates rather than the total match count.
	exact := got.Search("shared")
	if len(exact) < 2 || !exact[0].Duplicate || !exact[1].Duplicate ||
		exact[0].ID == exact[1].ID || exact[0].Server != "https://alpha.invalid" ||
		exact[1].Server != "https://bravo.invalid" {
		t.Fatalf("unexpected same-name matches: %+v", exact)
	}
	for i := range 3 {
		if m := got.Search("esz b.yaml"); len(m) == 0 || m[0].ID != exact[1].ID {
			t.Fatalf("search %d did not rank the aliased source first", i)
		}
	}
	if len(got.Issues()) != 2 || strings.Contains(fmt.Sprint(got.Issues()), "private-marker") {
		t.Fatalf("unexpected discovery issues: %+v", got.Issues())
	}
}

func TestBlockedInputsAndFileReferences(t *testing.T) {
	dir := t.TempDir()
	secret := filepath.Join(t.TempDir(), "outside.token")
	writeFixture(t, secret, "must-never-load")
	if err := os.Symlink(secret, filepath.Join(dir, "escape.token")); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mkfifo(filepath.Join(dir, "fifo"), 0600); err != nil {
		t.Fatal(err)
	}
	cases := map[string]struct {
		host, auth, context, reason string
	}{
		"exec":         {"https://unit.invalid", "    exec: {command: fixture-only, args: [do-not-render]}", shared, "Credential plugins"},
		"provider":     {"https://unit.invalid", "    auth-provider: {name: hidden-provider}", shared, "Legacy auth providers"},
		"basic":        {"https://unit.invalid", "    username: hidden-user\n    password: hidden-password", shared, "Username and password"},
		"impersonate":  {"https://unit.invalid", "    token: abc\n    as: not-viewer", shared, "Impersonation"},
		"no-auth":      {"https://unit.invalid", "    {}", shared, "A static token"},
		"control":      {"https://unit.invalid", "    token: abc", "- name: shared\n  context: {cluster: c, user: u, namespace: \"ops\\u202e\"}", "non-printing"},
		"missing":      {"https://unit.invalid", "    token: abc", "- name: shared\n  context: {cluster: absent, user: u}", "cluster stanza is missing"},
		"plain-http":   {"http://unit.invalid", "    token: abc", shared, "HTTPS endpoint"},
		"user-info":    {"https://password@unit.invalid", "    token: abc", shared, "HTTPS endpoint"},
		"encoded-path": {"https://unit.invalid/%2f", "    token: abc", shared, "HTTPS endpoint"},
		"dot-segment":  {"https://unit.invalid/a/../b", "    token: abc", shared, "HTTPS endpoint"},
		"double-slash": {"https://unit.invalid/a//", "    token: abc", shared, "HTTPS endpoint"},
	}
	for n, tc := range cases {
		t.Run(n, func(t *testing.T) {
			p := filepath.Join(dir, n+".yaml")
			writeFixture(t, p, configuration(tc.host, tc.auth, tc.context))
			r, err := Scan(context.Background(), Inputs{Files: []string{p}})
			if err != nil {
				t.Fatal(err)
			}
			rows := r.Search("")
			if len(rows) != 1 || !strings.Contains(rows[0].Blocked, tc.reason) {
				t.Fatalf("unexpected blocked state: %+v, issues %+v", rows, r.Issues())
			}
			if _, err := r.OpenMaterial(rows[0]); err != ErrBlocked {
				t.Fatalf("open blocked config = %v", err)
			}
		})
	}
	for _, file := range []string{"escape.token", "fifo", secret} {
		p := filepath.Join(dir, "ref.yaml")
		writeFixture(t, p, configuration("https://unit.invalid", "    tokenFile: "+file, shared))
		r, err := Scan(context.Background(), Inputs{Files: []string{p}})
		if err != nil {
			t.Fatal(err)
		}
		e := r.Search("")[0]
		if !e.FileToken || e.Blocked != "" {
			t.Fatalf("reference was accessed or rejected during inert scan: %+v", e)
		}
		if _, err := r.OpenMaterial(e); err != ErrFiles {
			t.Fatalf("invalid reference approved: %v", err)
		}
	}
}

func TestDiscoveryLimits(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "too-many.yaml")
	var contexts strings.Builder
	for i := range maxContexts + 1 {
		fmt.Fprintf(&contexts, "- name: c%04d\n  context: {cluster: c, user: u}\n", i)
	}
	writeFixture(t, p, configuration("https://example.invalid", "    token: fixture", contexts.String()))
	large := filepath.Join(dir, "large.yaml")
	f, err := os.Create(large)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(maxSourceSize + 1); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := Scan(context.Background(), Inputs{Files: []string{large, p}})
	if err != nil {
		t.Fatal(err)
	}
	if got := len(r.Search("")); got != maxContexts || len(r.Issues()) != 2 {
		t.Fatalf("limit result: %d contexts, %+v", got, r.Issues())
	}
}

func TestActiveContextUsesConfiguredOrder(t *testing.T) {
	dir := t.TempDir()
	first, second, pointer := filepath.Join(dir, "z.yaml"), filepath.Join(dir, "a.yaml"), filepath.Join(dir, "pointer.yaml")
	writeFixture(t, first, strings.Replace(configuration("https://first.invalid", "    exec: {command: fixture-only}", shared), "elsewhere", "", 1))
	writeFixture(t, second, strings.Replace(configuration("https://second.invalid", "    token: value-b", shared), "elsewhere", "shared", 1))
	writeFixture(t, pointer, "apiVersion: v1\nkind: Config\ncurrent-context: elsewhere\n")
	split := filepath.Join(t.TempDir(), "split.yaml")
	writeFixture(t, split, "apiVersion: v1\nkind: Config\ncurrent-context: shared\n")

	for _, tc := range []struct {
		name    string
		files   []string
		source  string
		note    string
		blocked bool
	}{
		{name: "first definition wins even if second declares it", files: []string{first, second}, source: first, blocked: true},
		{name: "reversed order selects other duplicate", files: []string{second, first}, source: second},
		{name: "first current context wins", files: []string{pointer, second}, note: "was not found"},
		{name: "directory-only remains inert", note: "No current context"},
		{name: "directory cannot supply definition", files: []string{split}, note: "was not found"},
		{name: "directory cannot supply declaration", files: []string{first}, note: "No current context"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, err := Scan(t.Context(), Inputs{Files: tc.files, Directories: []string{dir}})
			if err != nil {
				t.Fatal(err)
			}
			if rows := r.Search("shared"); len(rows) != 2 || !rows[0].Duplicate || !rows[1].Duplicate {
				t.Fatalf("same-name rows were lost: %+v", rows)
			}
			entry, note := r.Active()
			var expected string
			if tc.source != "" {
				expected, err = canonical(tc.source)
				if err != nil {
					t.Fatal(err)
				}
			}
			if entry.ID.Source != expected || (entry.Blocked != "") != tc.blocked || !strings.Contains(note, tc.note) ||
				(tc.source != "" && (note != "" || entry.ID.Context != "shared")) {
				t.Fatalf("active = %+v, %q", entry, note)
			}
		})
	}
}

func TestConfiguredReferenceDoesNotUseDirectoryOrShellContext(t *testing.T) {
	dir := t.TempDir()
	shell := filepath.Join(dir, "shell.yaml")
	writeFixture(t, shell, configuration("https://shell.invalid", "    token: shell", shared))
	named := filepath.Join(dir, "named.yaml")
	writeFixture(t, named, strings.Replace(configuration("https://configured.invalid", "    token: reference", shared), "elsewhere", "shared", 1))
	discovered := filepath.Join(dir, "unrelated.yaml")
	writeFixture(t, discovered, strings.Replace(configuration("https://other.invalid", "    token: directory", shared), "elsewhere", "shared", 1))
	link := filepath.Join(dir, "alias.yaml")
	if err := os.Symlink(named, link); err != nil {
		t.Fatal(err)
	}

	r, err := Scan(t.Context(), Inputs{
		Files: []string{shell}, Directories: []string{dir},
		Targets: []TargetRef{
			{Name: "named", File: named, AutoConnect: true},
			{Name: "duplicate", File: link, Context: "shared", AutoConnect: true},
			{Name: "mismatch", File: named, Context: "missing", AutoConnect: true},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	targets := r.ConfiguredTargets()
	if len(targets) != 3 || targets[0].Entry.ID.Context != "shared" ||
		targets[0].Entry.DisplayName() != "named" || targets[0].Problem != "" ||
		targets[1].Entry.ID != (ID{}) || !strings.Contains(targets[1].Problem, "already configured") ||
		targets[2].Entry.ID != (ID{}) || !strings.Contains(targets[2].Problem, "absent") {
		t.Fatalf("target binding failed: %+v", targets)
	}
	if active, _ := r.Active(); active.ID != (ID{}) {
		t.Fatalf("fleet or directory source overrode shell resolution: %+v", active)
	}
	got := r.Search("shared")
	if len(got) != 3 || !got[0].Duplicate || !got[1].Duplicate || !got[2].Duplicate {
		t.Fatalf("per-source duplicate identity lost: %+v", got)
	}
}
