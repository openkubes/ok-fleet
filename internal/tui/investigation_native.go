package tui

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/openkubes/ok-fleet/internal/fleet"
	"github.com/openkubes/ok-fleet/internal/resource"
)

const nativeDiagnosticsOrigin = "https://localhost:58427"

type nativeDiagnosticsProfile struct {
	Origin         string
	RouteCA        string
	Issuer         string
	IssuerCA       string
	Subject        string
	BrowserCommand string
	Targets        []nativeDiagnosticsTarget
}

type nativeDiagnosticsTarget struct {
	Source, Context, UID, Cluster, Namespace, Workload string
}

type nativeDiagnosticsIdentity struct {
	profile   nativeDiagnosticsProfile
	helper    string
	acquiring sync.Mutex
	mu        sync.Mutex
	sub       string
	session   string
	token     string
	expiry    time.Time
}

type nativeInvestigationClient struct {
	*investigationHTTPS
	nativeIdentity *nativeDiagnosticsIdentity
}

func (c *nativeInvestigationClient) prepare(ctx context.Context, selection investigationSelection, original investigationBinding) (investigationBinding, error) {
	if current, ok := c.bind(selection); !ok || current != original {
		return investigationBinding{}, errors.New("The native diagnostics session changed.")
	}
	if _, err := c.nativeIdentity.acquire(ctx); err != nil {
		return investigationBinding{}, err
	}
	current, ok := c.bind(selection)
	if !ok || current.target != original.target {
		return investigationBinding{}, errors.New("The native diagnostics target changed.")
	}
	return current, nil
}

// EnableLocalDiagnostics binds the approved private lab route to the existing
// public UAM client. Profiles specify scope and trust only, never credentials.
func (m *Model) EnableLocalDiagnostics(ctx context.Context, path string) error {
	profile, roots, err := readNativeDiagnosticsProfile(path)
	if err != nil {
		return err
	}
	helper, err := exec.LookPath("kubectl-oidc_login")
	if err != nil {
		return errors.New("The existing kubectl oidc-login credential helper is required.")
	}
	identity := &nativeDiagnosticsIdentity{profile: profile, helper: helper}
	if _, err := identity.acquire(ctx); err != nil {
		return err
	}
	client, err := newInvestigationHTTPS(profile.Origin, roots, identity)
	if err != nil {
		return err
	}
	m.diagnostics = &nativeInvestigationClient{investigationHTTPS: client, nativeIdentity: identity}
	return nil
}

func readNativeDiagnosticsProfile(path string) (nativeDiagnosticsProfile, *x509.CertPool, error) {
	invalid := errors.New("The local diagnostics profile or its trust roots are invalid.")
	file, err := os.Open(path)
	if err != nil {
		return nativeDiagnosticsProfile{}, nil, invalid
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > 64<<10 || info.Mode().Perm()&0o022 != 0 {
		return nativeDiagnosticsProfile{}, nil, invalid
	}
	decoder := json.NewDecoder(io.LimitReader(file, 64<<10))
	decoder.DisallowUnknownFields()
	var profile nativeDiagnosticsProfile
	if decoder.Decode(&profile) != nil || decoder.Decode(new(any)) != io.EOF ||
		profile.Origin != nativeDiagnosticsOrigin || profile.Subject == "" || len(profile.Targets) == 0 ||
		!filepath.IsAbs(profile.RouteCA) || !filepath.IsAbs(profile.IssuerCA) {
		return nativeDiagnosticsProfile{}, nil, invalid
	}
	issuer, err := url.Parse(profile.Issuer)
	if err != nil || issuer.Scheme != "https" || (issuer.Hostname() != "localhost" && issuer.Hostname() != "127.0.0.1") ||
		issuer.Port() == "" || issuer.User != nil || issuer.ForceQuery || issuer.RawQuery != "" || issuer.Fragment != "" ||
		!strings.HasPrefix(issuer.Path, "/realms/") {
		return nativeDiagnosticsProfile{}, nil, invalid
	}
	if profile.BrowserCommand != "" &&
		(!filepath.IsAbs(profile.BrowserCommand) || strings.ContainsAny(profile.BrowserCommand, " \t\r\n")) {
		return nativeDiagnosticsProfile{}, nil, invalid
	}
	for _, target := range profile.Targets {
		if !filepath.IsAbs(target.Source) || target.Context == "" || target.UID == "" || target.Cluster == "" ||
			target.Namespace == "" || target.Workload == "" {
			return nativeDiagnosticsProfile{}, nil, invalid
		}
	}
	roots := x509.NewCertPool()
	data, err := os.ReadFile(profile.RouteCA)
	if err != nil || !roots.AppendCertsFromPEM(data) {
		return nativeDiagnosticsProfile{}, nil, invalid
	}
	return profile, roots, nil
}

func (n *nativeDiagnosticsIdentity) bind(selection investigationSelection) (investigationBinding, bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.bound(selection)
}

func (n *nativeDiagnosticsIdentity) bound(selection investigationSelection) (investigationBinding, bool) {
	if n.session == "" || n.sub != n.profile.Subject || selection.kind != resource.Deployments {
		return investigationBinding{}, false
	}
	for _, target := range n.profile.Targets {
		if selection.fleet == (fleet.ID{Source: target.Source, Context: target.Context}) &&
			selection.key == (resource.Key{UID: target.UID, Namespace: target.Namespace, Name: target.Workload}) {
			return investigationBinding{target: investigationTarget{
				Cluster: target.Cluster, Namespace: target.Namespace, Workload: target.Workload,
			}, session: n.session}, true
		}
	}
	return investigationBinding{}, false
}

func (n *nativeDiagnosticsIdentity) bearer(ctx context.Context, selection investigationSelection, binding investigationBinding) (string, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	current, ok := n.bound(selection)
	if ctx.Err() != nil || !ok || current != binding || !time.Now().Before(n.expiry) {
		return "", errors.New("The native diagnostics session is unavailable.")
	}
	return n.token, nil
}

func (n *nativeDiagnosticsIdentity) acquire(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if !n.acquiring.TryLock() {
		return "", errors.New("A native UAM sign-in is already in progress.")
	}
	defer n.acquiring.Unlock()
	n.mu.Lock()
	if time.Until(n.expiry) > 5*time.Second {
		token := n.token
		n.mu.Unlock()
		return token, nil
	}
	n.mu.Unlock()

	cmd := exec.CommandContext(ctx, n.helper, "get-token", "--oidc-issuer-url="+n.profile.Issuer,
		"--oidc-client-id=ok2", "--oidc-pkce-method=S256", "--grant-type=authcode",
		"--oidc-use-access-token", "--token-cache-storage=none",
		"--listen-address=127.0.0.1:58429", "--oidc-redirect-url=http://127.0.0.1:58429/",
		"--certificate-authority="+n.profile.IssuerCA)
	if n.profile.BrowserCommand != "" {
		cmd.Args = append(cmd.Args, "--browser-command="+n.profile.BrowserCommand)
	}
	cmd.Stderr = io.Discard
	cmd.Env = slices.DeleteFunc(os.Environ(), func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		switch strings.ToUpper(name) {
		case "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY":
			return true
		default:
			return false
		}
	})
	const unavailable = "The local UAM sign-in did not provide an approved diagnostics session."
	output, err := cmd.Output()
	if err != nil || ctx.Err() != nil {
		return "", errors.New(unavailable)
	}
	var credential struct {
		Kind   string
		Status struct{ Token string }
	}
	if len(output) > 24<<10 || json.Unmarshal(bytes.TrimSpace(output), &credential) != nil ||
		credential.Kind != "ExecCredential" || !validInvestigationBearer(credential.Status.Token) {
		return "", errors.New(unavailable)
	}
	token := credential.Status.Token
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return "", errors.New(unavailable)
	}
	claimsJSON, err := base64.RawURLEncoding.DecodeString(parts[1])
	var claims struct {
		Issuer  string `json:"iss"`
		Aud     string `json:"aud"`
		Subject string `json:"sub"`
		Client  string `json:"azp"`
		Session string `json:"sid"`
		Issued  int64  `json:"iat"`
		Expires int64  `json:"exp"`
	}
	if err != nil || json.Unmarshal(claimsJSON, &claims) != nil || claims.Issuer != n.profile.Issuer ||
		claims.Aud != "openkubes-diagnostics" || claims.Client != "ok2" || claims.Subject != n.profile.Subject ||
		claims.Session == "" || claims.Expires-claims.Issued != 60 || time.Now().Unix() >= claims.Expires {
		return "", errors.New(unavailable)
	}
	// This runs only before binding a request. The facade validates the JWT
	// signature and target. A bound request can never refresh or change sessions.
	n.mu.Lock()
	defer n.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	n.sub, n.session, n.token, n.expiry = claims.Subject, claims.Session, token, time.Unix(claims.Expires, 0)
	return token, nil
}
