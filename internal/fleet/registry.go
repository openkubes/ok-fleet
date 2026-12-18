package fleet

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"unicode"

	"github.com/openkubes/ok-fleet/internal/resource"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/tools/clientcmd"
	api "k8s.io/client-go/tools/clientcmd/api"
)

type Inputs struct {
	Files, Directories []string
	Aliases            []Alias
	Targets            []TargetRef
	Custom             []resource.CustomKey
}

type Alias struct {
	Name, File, Context string
}

// TargetRef selects one context from a named local kubeconfig file.
type TargetRef struct {
	Name, File, Context string
	AutoConnect         bool
}

type ConfiguredTarget struct {
	TargetRef
	Entry   Entry
	Problem string
}

// ID is independent of aliases, display text, and kubeconfig current-context.
type ID struct {
	Source, Context string
}

type Revision [sha256.Size]byte

// Entry is a display descriptor. It holds no credential material or exec
// arguments. File references are represented only by their purpose.
type Entry struct {
	ID                   ID
	Revision             Revision
	Cluster, Account     string
	FleetName            string
	Namespace, Server    string
	TLSServerName, Auth  string
	CertificateAuthority bool
	FileCA, FileCert     bool
	FileKey, FileToken   bool
	Duplicate            bool
	Aliases              []string
	Blocked              string
}

type Issue struct {
	Path, Reason string
}

type Registry struct {
	entries    []Entry
	issues     []Issue
	sourceDir  map[string]string
	active     Entry
	activeNote string
	targets    []ConfiguredTarget
}

type candidate struct {
	path, root string
	configured bool
}

func Scan(ctx context.Context, inputs Inputs) (*Registry, error) {
	r := &Registry{sourceDir: make(map[string]string)}
	files, paths := r.candidates(ctx, inputs)
	currentByFile := make(map[string]string)
	remaining := int64(maxTotalBytes)
	var current string
	var configured int
	truncated := len(inputs.Files) > maxCandidates
	for _, f := range files {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if len(r.entries) >= maxContexts {
			truncated = truncated || f.configured
			r.addIssue("", "Context limit reached. Remaining sources were skipped.")
			break
		}
		size := min(int64(maxSourceSize), remaining)
		if size == 0 {
			truncated = truncated || f.configured
			r.addIssue("", "Total byte limit reached. Remaining sources were skipped.")
			break
		}
		raw, err := readRegular(f.root, f.path, size)
		if err != nil {
			truncated = truncated || f.configured && errors.Is(err, errFileSize)
			r.addIssue(f.path, sourceError(err))
			continue
		}
		remaining -= int64(len(raw))
		config, err := clientcmd.Load(raw)
		if err != nil {
			r.addIssue(f.path, "Invalid kubeconfig.")
			continue
		}
		currentByFile[f.path] = config.CurrentContext
		if f.configured && current == "" {
			current = config.CurrentContext
		}
		if len(config.Contexts) == 0 {
			if !f.configured || config.CurrentContext == "" {
				r.addIssue(f.path, "No contexts in this file.")
			}
			continue
		}
		r.sourceDir[f.path] = f.root
		rev := sha256.Sum256(raw)
		names := make([]string, 0, len(config.Contexts))
		for name := range config.Contexts {
			names = append(names, name)
		}
		sort.Strings(names)
		retained := min(len(names), maxContexts-len(r.entries))
		for _, name := range names[:retained] {
			r.entries = append(r.entries, describe(ID{Source: f.path, Context: name}, rev, config))
		}
		if f.configured {
			configured += retained
		}
		if retained < len(names) {
			truncated = truncated || f.configured
			r.addIssue(f.path, "Context limit reached. Additional context records were skipped.")
		}
	}
	entries := r.identify(inputs.Aliases)
	r.resolveTargets(inputs.Targets, paths, currentByFile, entries)
	r.setActive(current, configured, truncated)
	return r, ctx.Err()
}

func (r *Registry) ConfiguredTargets() []ConfiguredTarget { return slices.Clone(r.targets) }

func (r *Registry) resolveTargets(refs []TargetRef, paths, currentByFile map[string]string, entries map[ID]*Entry) {
	for _, ref := range refs {
		target := ConfiguredTarget{TargetRef: ref}
		path := paths[ref.File]
		current, loaded := currentByFile[path]
		selected := ref.Context
		if selected == "" {
			selected = current
		}
		entry := entries[ID{Source: path, Context: selected}]
		switch {
		case !loaded:
			target.Problem = "Kubeconfig unavailable. See discovery issues."
		case selected == "":
			target.Problem = "Kubeconfig has no current context. Specify a context in the fleet file."
		case entry == nil:
			target.Problem = "Selected context is absent from that kubeconfig."
		case entry.FleetName != "":
			target.Problem = "Same source and context already configured as " + entry.FleetName + "."
		default:
			entry.FleetName = ref.Name
			target.Entry, target.Problem = *entry, entry.Blocked
		}
		r.targets = append(r.targets, target)
	}
}

// Active returns the startup context, or a status message when no configured
// file can identify one. Directory discoveries only participate in manual selection.
func (r *Registry) Active() (Entry, string) { return r.active, r.activeNote }

func (r *Registry) setActive(current string, configured int, truncated bool) {
	switch {
	case truncated:
		r.activeNote = "Discovery limits prevented resolving the current context."
	case current == "":
		r.activeNote = "No current context declared in configured files."
	default:
		// Configured files precede directory scans. Preserve the first context
		// definition in file order without merging its cluster or user records.
		for _, entry := range r.entries[:configured] {
			if entry.ID.Context == current {
				r.active = entry
				return
			}
		}
		r.activeNote = "Current context was not found in configured files."
	}
}

func describe(id ID, rev Revision, config *api.Config) Entry {
	e := Entry{ID: id, Revision: rev, Namespace: "default"}
	c := config.Contexts[id.Context]
	if c == nil || id.Context == "" {
		e.Blocked = "The context entry is empty."
		return e
	}
	e.Cluster, e.Account = c.Cluster, c.AuthInfo
	if c.Namespace != "" {
		e.Namespace = c.Namespace
	}
	var a *api.AuthInfo
	if c.AuthInfo != "" {
		a = config.AuthInfos[c.AuthInfo]
	}
	e.Auth, e.Blocked = credentials(a)
	if a != nil {
		e.FileCert = a.ClientCertificate != "" && len(a.ClientCertificateData) == 0
		e.FileKey = a.ClientKey != "" && len(a.ClientKeyData) == 0
		e.FileToken = a.TokenFile != "" && e.Auth == "Static token"
	}
	cluster := config.Clusters[c.Cluster]
	if cluster == nil || c.Cluster == "" {
		e.Blocked = "The cluster stanza is missing from this file."
		return e
	}
	endpoint, err := targetURL(cluster.Server)
	if err == nil {
		e.Server = endpoint.String()
		e.TLSServerName = endpoint.Hostname()
		if cluster.TLSServerName != "" && validHost(cluster.TLSServerName) {
			e.TLSServerName = cluster.TLSServerName
		}
	}
	e.CertificateAuthority = len(cluster.CertificateAuthorityData) != 0 || cluster.CertificateAuthority != ""
	e.FileCA = cluster.CertificateAuthority != "" && len(cluster.CertificateAuthorityData) == 0
	switch {
	case unsafeLabel(e.ID.Context) || unsafeLabel(e.ID.Source) || unsafeLabel(e.Cluster) ||
		unsafeLabel(e.Account) || unsafeLabel(e.Namespace):
		e.Blocked = "A target identity field contains non-printing characters."
	case len(validation.IsDNS1123Label(e.Namespace)) != 0:
		e.Blocked = "The namespace is not a valid Kubernetes namespace name."
	case cluster.InsecureSkipTLSVerify:
		e.Blocked = "TLS verification is disabled in this kubeconfig."
	case cluster.ProxyURL != "":
		e.Blocked = "Configured proxies are unavailable in Run 1."
	case err != nil:
		e.Blocked = "The server must be an unambiguous HTTPS endpoint."
	case cluster.TLSServerName != "" && !validHost(cluster.TLSServerName):
		e.Blocked = "The TLS server name is invalid."
	}
	return e
}

func unsafeLabel(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool { return !unicode.IsPrint(r) })
}

func (r *Registry) addIssue(path, reason string) {
	r.issues = append(r.issues, Issue{Path: path, Reason: reason})
}

func sourceError(err error) string {
	switch {
	case errors.Is(err, errFileType):
		return "Only regular files are supported."
	case errors.Is(err, errFileSize):
		return "Source exceeds the remaining byte limit."
	case errors.Is(err, errOutside):
		return "Symlink leaves the approved location."
	default:
		return "Source could not be read."
	}
}

func (r *Registry) candidates(ctx context.Context, inputs Inputs) ([]candidate, map[string]string) {
	var files []candidate
	seen := make(map[string]bool)
	paths := make(map[string]string)
	examined := 0
	add := func(p, root string, configured bool) {
		resolved, err := canonical(p)
		switch {
		case err != nil:
			r.addIssue(p, "Source does not exist or cannot be resolved.")
		case !inside(root, resolved):
			r.addIssue(p, sourceError(errOutside))
		default:
			paths[p] = resolved
			if !seen[resolved] {
				seen[resolved] = true
				files = append(files, candidate{path: resolved, root: root, configured: configured})
			}
		}
	}
	addFile := func(p string, startup bool) bool {
		if ctx.Err() != nil || examined == maxCandidates {
			return false
		}
		examined++
		root, err := canonical(filepath.Dir(p))
		if err != nil {
			r.addIssue(p, "Source directory could not be resolved.")
		} else {
			add(p, root, startup)
		}
		return true
	}
	for _, p := range inputs.Files {
		if !addFile(p, true) {
			break
		}
	}
	for _, target := range inputs.Targets {
		if paths[target.File] != "" {
			continue
		}
		if !addFile(target.File, false) {
			break
		}
	}
	targetPaths := make(map[string]string, len(inputs.Targets))
	for _, ref := range inputs.Targets {
		targetPaths[ref.File] = paths[ref.File]
	}
	for _, dir := range inputs.Directories {
		if ctx.Err() != nil || examined == maxCandidates {
			break
		}
		examined++
		root, err := canonical(dir)
		if err != nil {
			r.addIssue(dir, "Directory could not be resolved.")
			continue
		}
		tree, err := os.OpenRoot(root)
		if err != nil {
			r.addIssue(dir, "Directory could not be opened.")
			continue
		}
		f, err := tree.Open(".")
		if err != nil {
			tree.Close()
			r.addIssue(dir, "Directory could not be read.")
			continue
		}
		children, _ := f.ReadDir(maxCandidates - examined + 1)
		f.Close()
		tree.Close()
		sort.Slice(children, func(i, j int) bool { return children[i].Name() < children[j].Name() })
		for _, child := range children {
			if examined == maxCandidates || ctx.Err() != nil {
				break
			}
			examined++
			if !child.IsDir() {
				add(filepath.Join(root, child.Name()), root, false)
			}
		}
	}
	if examined == maxCandidates {
		r.addIssue("", "Discovery candidate limit reached. Select additional files explicitly.")
	}
	return files, targetPaths
}

func (r *Registry) identify(aliases []Alias) map[ID]*Entry {
	counts := make(map[string]int, len(r.entries))
	byID := make(map[ID]*Entry, len(r.entries))
	for i := range r.entries {
		e := &r.entries[i]
		counts[e.ID.Context]++
		byID[e.ID] = e
	}
	for i := range r.entries {
		e := &r.entries[i]
		e.Duplicate = counts[e.ID.Context] > 1
	}
	for _, alias := range aliases {
		file, err := canonical(alias.File)
		e := byID[ID{Source: file, Context: alias.Context}]
		if err != nil || e == nil {
			r.addIssue(alias.File, "Alias target is absent from the discovered contexts.")
			continue
		}
		e.Aliases = append(e.Aliases, alias.Name)
	}
	for i := range r.entries {
		sort.Strings(r.entries[i].Aliases)
	}
	return byID
}

func (r *Registry) Issues() []Issue { return slices.Clone(r.issues) }

func (r *Registry) Validate(e Entry) error {
	_, err := r.current(e)
	return err
}

func (r *Registry) current(e Entry) ([]byte, error) {
	root, ok := r.sourceDir[e.ID.Source]
	if !ok {
		return nil, ErrChanged
	}
	// Catch a canonical source replaced by a symlink, including parent changes.
	resolved, err := canonical(e.ID.Source)
	if err != nil || resolved != e.ID.Source {
		return nil, ErrChanged
	}
	raw, err := readRegular(root, e.ID.Source, maxSourceSize)
	if err != nil || Revision(sha256.Sum256(raw)) != e.Revision {
		return nil, ErrChanged
	}
	return raw, nil
}

// OpenMaterial reconstructs credentials for the selected source revision.
func (r *Registry) OpenMaterial(e Entry) (Material, error) {
	raw, err := r.current(e)
	if err != nil {
		return Material{}, err
	}
	config, err := clientcmd.Load(raw)
	if err != nil {
		return Material{}, ErrChanged
	}
	e = describe(e.ID, e.Revision, config)
	if e.Blocked != "" {
		return Material{}, ErrBlocked
	}
	cluster := config.Clusters[e.Cluster]
	a := config.AuthInfos[e.Account]
	m := Material{Server: e.Server, TLSServerName: e.TLSServerName, Namespace: e.Namespace, Token: a.Token}
	if m.CA, err = reference(e.ID.Source, cluster.CertificateAuthorityData, cluster.CertificateAuthority); err != nil {
		return Material{}, err
	}
	if m.Certificate, err = reference(e.ID.Source, a.ClientCertificateData, a.ClientCertificate); err != nil {
		return Material{}, err
	}
	if m.Key, err = reference(e.ID.Source, a.ClientKeyData, a.ClientKey); err != nil {
		return Material{}, err
	}
	if e.FileToken {
		token, err := reference(e.ID.Source, nil, a.TokenFile)
		if err != nil {
			return Material{}, err
		}
		m.Token = string(bytes.TrimSpace(token))
	}
	if e.Auth == "Static token" && !validToken(m.Token) {
		return Material{}, ErrToken
	}
	return m, nil
}

func reference(source string, inline []byte, p string) ([]byte, error) {
	if len(inline) != 0 || p == "" {
		return inline, nil
	}
	root := filepath.Dir(source)
	if !filepath.IsAbs(p) {
		p = filepath.Join(root, p)
	}
	// References outside the source directory must be moved alongside the
	// source, or supplied inline by the kubeconfig owner.
	if !inside(root, p) {
		return nil, ErrFiles
	}
	resolved, err := canonical(p)
	if err != nil || !inside(root, resolved) {
		return nil, ErrFiles
	}
	data, err := readRegular(root, resolved, maxSourceSize)
	if err != nil || len(data) == 0 {
		return nil, ErrFiles
	}
	return data, nil
}

func validToken(token string) bool {
	if token == "" || len(token) > 64<<10 {
		return false
	}
	return !strings.ContainsFunc(token, func(c rune) bool { return c <= ' ' || c >= 127 })
}
