package tui

import (
	"context"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/openkubes/ok-fleet/internal/fleet"
	"github.com/openkubes/ok-fleet/internal/resource"
	"golang.org/x/oauth2"
)

const (
	nativeKindOrigin   = "https://localhost:58427"
	nativeKindIssuer   = "https://localhost:58425/realms/diag"
	nativeSharedOrigin = "https://diagnostics.ok-shared.internal"
	nativeSharedIssuer = "https://keycloak.ok-shared.internal/realms/openkubes"
)

type nativeDiagnosticsProfile struct {
	Origin         string
	RouteCA        string
	ClientCertFile string
	ClientKeyFile  string
	Issuer         string
	IssuerCA       string
	Subject        string
	BrowserCommand string
	Targets        []nativeDiagnosticsTarget
}

type nativeDiagnosticsTarget struct {
	Source, Context, UID, Cluster, Namespace, Workload string
}

const nativeSessionLifetime = time.Hour

var errNativeSessionEnded = errors.New("The diagnostics session ended. Start a new OK2 session.")

type nativeDiagnosticsIdentity struct {
	profile      nativeDiagnosticsProfile
	authenticate func(context.Context, *oauth2.Token) (*oauth2.Token, error)
	mu           sync.Mutex
	renewing     chan struct{}
	closed       bool
	sub          string
	session      string
	token        *oauth2.Token
	expiry       time.Time
}

type nativeInvestigationClient struct {
	*investigationHTTPS
	nativeIdentity *nativeDiagnosticsIdentity
	lifetime       context.Context
	endSession     context.CancelFunc
}

func (c *nativeInvestigationClient) sessionEnded() bool {
	return c.lifetime != nil && c.lifetime.Err() != nil
}

func (c *nativeInvestigationClient) close() {
	if c.endSession != nil {
		c.endSession()
	}
	c.nativeIdentity.mu.Lock()
	defer c.nativeIdentity.mu.Unlock()
	c.nativeIdentity.closed = true
	c.nativeIdentity.sub, c.nativeIdentity.session, c.nativeIdentity.token = "", "", nil
}

func (c *nativeInvestigationClient) accessExpiry() time.Time {
	c.nativeIdentity.mu.Lock()
	defer c.nativeIdentity.mu.Unlock()
	return c.nativeIdentity.expiry
}

func (c *nativeInvestigationClient) renewSession() {
	// If Keycloak cannot renew the current authorization, do not allow an
	// admitted request to continue beyond the held access token's expiry.
	ctx, cancel := context.WithDeadline(c.lifetime, c.accessExpiry())
	defer cancel()
	if _, err := c.nativeIdentity.acquire(ctx, ctx); errors.Is(err, errNativeSessionEnded) ||
		(err != nil && !time.Now().Before(c.accessExpiry())) {
		c.close()
	}
}

func (c *nativeInvestigationClient) keepSessionAlive() {
	defer c.close()
	timer := time.NewTimer(min(15*time.Second, time.Until(c.accessExpiry())))
	defer timer.Stop()
	for {
		select {
		case <-c.lifetime.Done():
			return
		case <-timer.C:
			c.renewSession()
			if c.sessionEnded() {
				return
			}
			timer.Reset(min(15*time.Second, time.Until(c.accessExpiry())))
		}
	}
}

func (c *nativeInvestigationClient) investigate(ctx context.Context, selection investigationSelection, binding investigationBinding) (investigationResponse, error) {
	if c.lifetime == nil {
		return c.investigationHTTPS.investigate(ctx, selection, binding)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(c.lifetime, cancel)
	defer stop()
	if c.sessionEnded() {
		return investigationResponse{}, errNativeSessionEnded
	}
	return c.investigationHTTPS.investigate(ctx, selection, binding)
}

func (c *nativeInvestigationClient) prepare(ctx context.Context, selection investigationSelection, original investigationBinding) (investigationBinding, error) {
	if current, ok := c.bind(selection); !ok || current != original {
		return investigationBinding{}, errors.New("The native diagnostics session changed.")
	}
	// A dispatched refresh may rotate the one-time refresh token. Let that
	// exchange finish for this session even if the user dismisses this view.
	exchange := ctx
	if c.lifetime != nil {
		exchange = c.lifetime
	}
	if _, err := c.nativeIdentity.acquire(ctx, exchange); err != nil {
		if errors.Is(err, errNativeSessionEnded) {
			c.close()
		}
		return investigationBinding{}, err
	}
	if err := ctx.Err(); err != nil {
		return investigationBinding{}, err
	}
	current, ok := c.bind(selection)
	if !ok || current.target != original.target {
		return investigationBinding{}, errors.New("The native diagnostics target changed.")
	}
	return current, nil
}

// EnableLocalDiagnostics binds an approved diagnostics route to the existing
// public UAM client. Profiles reference device credential files without embedding them.
func (m *Model) EnableLocalDiagnostics(ctx context.Context, path string) error {
	profile, roots, err := readNativeDiagnosticsProfile(path)
	if err != nil {
		return err
	}
	authenticate, err := nativeTokenSource(profile)
	if err != nil {
		return err
	}
	identity := &nativeDiagnosticsIdentity{profile: profile, authenticate: authenticate}
	timeout, err := nativeExecutionTimeout(os.Getenv("AGENT_TIMEOUT_SECONDS"))
	if err != nil {
		return err
	}
	client, err := newNativeInvestigationHTTPS(profile, roots, identity)
	if err != nil {
		return err
	}
	signIn, stopSignIn := context.WithTimeout(ctx, 2*time.Minute)
	defer stopSignIn()
	if _, err := identity.acquire(signIn, signIn); err != nil {
		return err
	}
	if previous, ok := m.diagnostics.(*nativeInvestigationClient); ok {
		previous.close()
	}
	client.timeout, client.client.Timeout = timeout, timeout
	lifetime, cancel := context.WithTimeout(ctx, nativeSessionLifetime)
	native := &nativeInvestigationClient{investigationHTTPS: client, nativeIdentity: identity,
		lifetime: lifetime, endSession: cancel}
	m.diagnostics = native
	go native.keepSessionAlive()
	return nil
}

func nativeExecutionTimeout(value string) (time.Duration, error) {
	if value == "" {
		return investigationTimeout, nil
	}
	seconds, err := strconv.Atoi(value)
	if err != nil || len(value) > 4 || value[0] < '0' || value[0] > '9' || seconds < 1 || seconds > 3600 {
		return 0, errors.New("AGENT_TIMEOUT_SECONDS must be an integer from 1 to 3600.")
	}
	return time.Duration(seconds) * time.Second, nil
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
		profile.Subject == "" || len(profile.Targets) == 0 ||
		!filepath.IsAbs(profile.RouteCA) || !filepath.IsAbs(profile.IssuerCA) {
		return nativeDiagnosticsProfile{}, nil, invalid
	}
	kindPair := profile.Origin == nativeKindOrigin && profile.Issuer == nativeKindIssuer
	sharedPair := profile.Origin == nativeSharedOrigin && profile.Issuer == nativeSharedIssuer
	switch {
	case kindPair:
		if profile.ClientCertFile != "" || profile.ClientKeyFile != "" {
			return nativeDiagnosticsProfile{}, nil, invalid
		}
	case sharedPair:
		if !filepath.IsAbs(profile.ClientCertFile) || !filepath.IsAbs(profile.ClientKeyFile) {
			return nativeDiagnosticsProfile{}, nil, invalid
		}
	default:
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
	roots, err := nativeDiagnosticsRoots(profile.RouteCA)
	if err != nil {
		return nativeDiagnosticsProfile{}, nil, invalid
	}
	return profile, roots, nil
}

func nativeDiagnosticsRoots(file string) (*x509.CertPool, error) {
	roots := x509.NewCertPool()
	data, err := os.ReadFile(file)
	if err != nil || !roots.AppendCertsFromPEM(data) {
		return nil, errors.New("The diagnostics trust roots are unavailable.")
	}
	return roots, nil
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
	if ctx.Err() != nil || !ok || current != binding || n.token == nil || !time.Now().Before(n.expiry) {
		return "", errors.New("The native diagnostics session is unavailable.")
	}
	return n.token.AccessToken, nil
}

func (n *nativeDiagnosticsIdentity) acquire(ctx, exchange context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	n.mu.Lock()
	if n.renewing == nil {
		n.renewing = make(chan struct{}, 1)
	}
	renewing := n.renewing
	n.mu.Unlock()
	select {
	case renewing <- struct{}{}:
		defer func() { <-renewing }()
	case <-ctx.Done():
		return "", ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	n.mu.Lock()
	if n.closed {
		n.mu.Unlock()
		return "", errNativeSessionEnded
	}
	if n.token != nil && time.Until(n.expiry) > 20*time.Second {
		token := n.token.AccessToken
		n.mu.Unlock()
		return token, nil
	}
	current := n.token
	n.mu.Unlock()

	const unavailable = "The local UAM sign-in did not provide an approved diagnostics session."
	issued, err := n.authenticate(exchange, current)
	if err != nil {
		var rejected *oauth2.RetrieveError
		if current != nil && errors.As(err, &rejected) &&
			(rejected.ErrorCode != "" || (rejected.Response != nil &&
				rejected.Response.StatusCode >= 400 && rejected.Response.StatusCode < 500)) {
			return "", errNativeSessionEnded
		}
		return "", errors.New(unavailable)
	}
	if exchange.Err() != nil {
		return "", errors.New(unavailable)
	}
	invalid := errors.New(unavailable)
	if current != nil {
		invalid = errNativeSessionEnded
	}
	if issued == nil || issued.RefreshToken == "" || !validInvestigationBearer(issued.AccessToken) ||
		(current != nil && issued.RefreshToken == current.RefreshToken) {
		return "", invalid
	}
	token := issued.AccessToken
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return "", invalid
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
	now := time.Now().Unix()
	if err != nil || json.Unmarshal(claimsJSON, &claims) != nil || claims.Issuer != n.profile.Issuer ||
		claims.Aud != "openkubes-diagnostics" || claims.Client != "ok2" || claims.Subject != n.profile.Subject ||
		claims.Session == "" || claims.Expires-claims.Issued != 60 || claims.Issued > now || now >= claims.Expires {
		return "", invalid
	}
	// This runs only before binding a request. The facade validates the JWT
	// signature and target. A bound request can never refresh or change sessions.
	n.mu.Lock()
	defer n.mu.Unlock()
	if err := exchange.Err(); err != nil {
		return "", err
	}
	if n.closed || (n.session != "" && n.session != claims.Session) {
		return "", errNativeSessionEnded
	}
	issued.Expiry = time.Unix(claims.Expires, 0)
	n.sub, n.session, n.token, n.expiry = claims.Subject, claims.Session, issued, issued.Expiry
	return token, nil
}
