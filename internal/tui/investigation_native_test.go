package tui

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/openkubes/ok-fleet/internal/fleet"
	"github.com/openkubes/ok-fleet/internal/resource"
	"golang.org/x/oauth2"
)

func TestNativeDiagnosticsBindsConfiguredFleetSourceAndObjectUID(t *testing.T) {
	target := nativeDiagnosticsTarget{
		Source: "/lab/a.yaml", Context: "same-context", UID: "deployment-on-a",
		Cluster: "lab-a", Namespace: "synthetic", Workload: "same-name",
	}
	identity := nativeDiagnosticsIdentity{profile: nativeDiagnosticsProfile{
		Subject: "approved-subject", Targets: []nativeDiagnosticsTarget{target},
	}}
	selected := investigationSelection{
		fleet: fleet.ID{Source: target.Source, Context: target.Context}, kind: resource.Deployments,
		key: resource.Key{UID: target.UID, Namespace: target.Namespace, Name: target.Workload},
	}
	if _, ok := identity.bind(selected); ok {
		t.Fatal("bound a target before native sign-in")
	}
	identity.sub, identity.session = "approved-subject", "approved-session"
	if binding, ok := identity.bind(selected); !ok || binding.target.Cluster != "lab-a" || binding.session != "approved-session" {
		t.Fatal("did not bind the exact signed-in target")
	}
	other := selected
	other.fleet.Source = "/lab/b.yaml"
	if _, ok := identity.bind(other); ok {
		t.Fatal("bound a same-named workload from another source")
	}
	other = selected
	other.key.UID = "replacement-on-a"
	if _, ok := identity.bind(other); ok {
		t.Fatal("bound a replacement Deployment")
	}
}

func TestNativeDiagnosticsRenewsBeforeBindingRequest(t *testing.T) {
	for _, tc := range []struct {
		name, subject, session       string
		cancel, switchTarget, reused bool
	}{
		{name: "same session", subject: "approved-subject", session: "original-session"},
		{name: "changed session", subject: "approved-subject", session: "other-session"},
		{name: "unrotated refresh token", subject: "approved-subject", session: "original-session", reused: true},
		{name: "wrong subject", subject: "different-subject", session: "original-session"},
		{name: "cancel after renewal", subject: "approved-subject", session: "original-session", cancel: true},
		{name: "selection changes after renewal", subject: "approved-subject", session: "original-session", switchTarget: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, fixture := investigationModel(t)
			profile := nativeDiagnosticsProfile{Issuer: "https://localhost:58425/realms/diag", Subject: "approved-subject",
				Targets: []nativeDiagnosticsTarget{{
					Source: fixture.selection.fleet.Source, Context: fixture.selection.fleet.Context,
					UID: fixture.selection.key.UID, Cluster: fixture.binding.target.Cluster,
					Namespace: fixture.selection.key.Namespace, Workload: fixture.selection.key.Name,
				}},
			}
			now := time.Now().Unix()
			claims, err := json.Marshal(map[string]any{
				"iss": profile.Issuer, "aud": "openkubes-diagnostics", "azp": "ok2", "sub": tc.subject,
				"sid": tc.session, "iat": now, "exp": now + 60,
			})
			if err != nil {
				t.Fatal(err)
			}
			token := "fixture." + base64.RawURLEncoding.EncodeToString(claims) + ".fixture"
			identity := &nativeDiagnosticsIdentity{profile: profile, sub: profile.Subject,
				session: "original-session", token: &oauth2.Token{AccessToken: "expired-token", RefreshToken: "original-refresh"},
				expiry: time.Now().Add(-time.Second)}
			identity.authenticate = func(_ context.Context, current *oauth2.Token) (*oauth2.Token, error) {
				if current == nil || current.RefreshToken != "original-refresh" {
					t.Fatal("renewal did not use the authenticated session's refresh credential")
				}
				refresh := "rotated-refresh"
				if tc.reused {
					refresh = current.RefreshToken
				}
				return &oauth2.Token{AccessToken: token, RefreshToken: refresh}, nil
			}
			old, ok := identity.bind(fixture.selection)
			if !ok {
				t.Fatal("configured target is missing")
			}
			if _, err := identity.bearer(t.Context(), fixture.selection, old); err == nil {
				t.Fatal("an expired token was available to a bound request")
			}
			var calls atomic.Int32
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				var target investigationTarget
				if err := json.NewDecoder(r.Body).Decode(&target); err != nil || target != old.target ||
					r.Header.Get("Authorization") != "Bearer "+token {
					t.Error("request was not bound to the renewed credential and selected target")
				}
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("X-Invocation-Id", "inv-fixture")
				io.WriteString(w, investigationJSON)
			}))
			t.Cleanup(server.Close)
			client, err := newInvestigationHTTPS(server.URL, server.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs, identity)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(client.client.CloseIdleConnections)
			lifetime, endSession := context.WithCancel(t.Context())
			t.Cleanup(endSession)
			m.diagnostics = &nativeInvestigationClient{investigationHTTPS: client, nativeIdentity: identity,
				lifetime: lifetime, endSession: endSession}
			prepared := m.startInvestigation()()
			m.Update(tea.WindowSizeMsg{Width: 100, Height: 36})
			if calls.Load() != 0 {
				t.Fatal("renewal issued an investigation")
			}
			rejected := tc.session != old.session || tc.subject != profile.Subject || tc.reused
			if !rejected && !strings.Contains(m.View().Content, "Investigation in progress") {
				t.Fatal("same-session renewal lost the progress view")
			}
			if tc.cancel {
				m.Update(key(tea.KeyEscape))
			}
			if tc.switchTarget {
				m.active = 1
			}
			_, request := m.Update(prepared)
			switch {
			case tc.cancel || tc.switchTarget:
				if request != nil || m.investigation != nil || calls.Load() != 0 {
					t.Fatal("a cancelled or changed selection reached the facade")
				}
			case rejected:
				if request != nil || calls.Load() != 0 || !identity.closed ||
					!strings.Contains(m.View().Content, "session ended") {
					t.Fatal("invalid renewal reached the facade or did not close the old session visibly")
				}
			default:
				if request == nil || m.investigation.binding != old || identity.token.RefreshToken != "rotated-refresh" {
					t.Fatal("the investigation did not bind after renewal")
				}
				if got, err := identity.bearer(t.Context(), fixture.selection, old); err != nil || got != token {
					t.Fatal("legitimate rotation invalidated the authenticated session binding")
				}
				m.Update(request())
				if calls.Load() != 1 || !strings.Contains(m.View().Content, "CrashLoopBackOff") {
					t.Fatal("one authorized investigation did not complete")
				}
			}
		})
	}
}

func TestNativeDiagnosticsStopsSignInBeforeDispatch(t *testing.T) {
	for _, deadline := range []bool{false, true} {
		name := "escape"
		if deadline {
			name = "deadline"
		}
		t.Run(name, func(t *testing.T) {
			m, fixture := investigationModel(t)
			if deadline {
				ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
				t.Cleanup(cancel)
				m.ctx = ctx
			}
			entered := make(chan struct{})
			identity := nativeIdentityForSelection(fixture)
			identity.authenticate = func(ctx context.Context, _ *oauth2.Token) (*oauth2.Token, error) {
				close(entered)
				<-ctx.Done()
				return nil, ctx.Err()
			}
			expired := time.Now().Add(-time.Minute)
			identity.expiry = expired
			var calls atomic.Int32
			server := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
				calls.Add(1)
			}))
			t.Cleanup(server.Close)
			client, err := newInvestigationHTTPS(server.URL, server.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs, identity)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(client.client.CloseIdleConnections)
			m.diagnostics = &nativeInvestigationClient{investigationHTTPS: client, nativeIdentity: identity}
			cmd := m.startInvestigation()
			replies := make(chan tea.Msg, 1)
			go func() { replies <- cmd() }()
			t.Cleanup(m.closeInvestigation)
			select {
			case <-entered:
			case <-time.After(time.Second):
				t.Fatal("sign-in did not start")
			}
			if !deadline {
				m.Update(key(tea.KeyEscape))
			}
			select {
			case reply := <-replies:
				if _, request := m.Update(reply); request != nil {
					t.Fatal("interrupted sign-in dispatched a request")
				}
			case <-time.After(5 * time.Second):
				t.Fatal("interrupted sign-in did not finish")
			}
			if calls.Load() != 0 || identity.session != fixture.binding.session ||
				identity.sub != identity.profile.Subject || identity.token.AccessToken != "fixture-token" || identity.expiry != expired {
				t.Fatal("interrupted sign-in changed the credential or reached the facade")
			}
			if len(identity.renewing) != 0 {
				t.Fatal("interrupted sign-in blocked future attempts")
			}
			if deadline && !strings.Contains(m.View().Content, "Diagnostics sign-in deadline elapsed") {
				t.Fatal("the sign-in deadline was not visible")
			}
		})
	}
}

func TestNativeDiagnosticsIgnoresPreparationFromClosedView(t *testing.T) {
	m, fixture := investigationModel(t)
	identity := nativeIdentityForSelection(fixture)
	// No network call is expected. Both views use the same local credential.
	client := &investigationHTTPS{identity: identity}
	m.diagnostics = &nativeInvestigationClient{investigationHTTPS: client, nativeIdentity: identity}
	late := m.startInvestigation()()
	m.Update(key(tea.KeyEscape))
	if m.startInvestigation() == nil {
		t.Fatal("could not start a new preparation")
	}
	current := m.investigation
	if _, request := m.Update(late); request != nil || m.investigation != current ||
		!current.preparing || current.message != "" || current.report.InvocationID != "" {
		t.Fatal("a stale preparation changed the new view")
	}
}

func nativeIdentityForSelection(fixture *investigationFixtureClient) *nativeDiagnosticsIdentity {
	target := nativeDiagnosticsTarget{
		Source: fixture.selection.fleet.Source, Context: fixture.selection.fleet.Context,
		UID: fixture.selection.key.UID, Cluster: fixture.binding.target.Cluster,
		Namespace: fixture.selection.key.Namespace, Workload: fixture.selection.key.Name,
	}
	return &nativeDiagnosticsIdentity{
		profile: nativeDiagnosticsProfile{Subject: "approved-subject", Targets: []nativeDiagnosticsTarget{target}},
		sub:     "approved-subject", session: fixture.binding.session, token: &oauth2.Token{AccessToken: "fixture-token", RefreshToken: "fixture-refresh"},
		expiry: time.Now().Add(time.Minute),
	}
}

func TestNativeExecutionTimeoutBounds(t *testing.T) {
	for value, want := range map[string]time.Duration{"": 300 * time.Second, "1": time.Second, "3600": time.Hour} {
		got, err := nativeExecutionTimeout(value)
		if got != want || err != nil {
			t.Errorf("timeout %q: got %v, %v; want %v", value, got, err, want)
		}
	}
	for _, value := range []string{"0", "-1", "3601", "3600.0", "nan", " 300", "+300"} {
		if _, err := nativeExecutionTimeout(value); err == nil {
			t.Errorf("accepted invalid timeout %q", value)
		}
	}
}

func TestNativeDiagnosticsSessionEndCancelsAdmittedRequest(t *testing.T) {
	for _, name := range []string{"revoked", "client-disabled", "unreachable-at-expiry", "session-deadline"} {
		t.Run(name, func(t *testing.T) {
			testNativeSessionCancellation(t, name)
		})
	}
}

func testNativeSessionCancellation(t *testing.T, reason string) {
	m, fixture := investigationModel(t)
	identity := nativeIdentityForSelection(fixture)
	admitted := make(chan struct{})
	disconnected := make(chan struct{})
	server := httptest.NewTLSServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		close(admitted)
		select {
		case <-r.Context().Done():
			close(disconnected)
		case <-time.After(6 * time.Second):
		}
	}))
	t.Cleanup(server.Close)
	client, err := newInvestigationHTTPS(server.URL, server.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs, identity)
	if err != nil {
		t.Fatal(err)
	}
	var ctx context.Context
	var endSession context.CancelFunc
	if reason == "session-deadline" {
		ctx, endSession = context.WithTimeout(t.Context(), 2*time.Second)
	} else {
		ctx, endSession = context.WithCancel(t.Context())
	}
	t.Cleanup(endSession)
	native := &nativeInvestigationClient{investigationHTTPS: client, nativeIdentity: identity,
		lifetime: ctx, endSession: endSession}
	m.diagnostics = native
	_, request := m.Update(m.startInvestigation()())
	if request == nil {
		t.Fatal("authorized invocation was never dispatched")
	}
	results := make(chan tea.Msg, 1)
	go func() { results <- request() }()
	select {
	case <-admitted:
	case <-time.After(time.Second):
		t.Fatal("request did not reach the facade")
	}
	switch reason {
	case "revoked", "client-disabled":
		code := "invalid_grant"
		if reason == "client-disabled" {
			code = "unauthorized_client"
		}
		identity.mu.Lock()
		identity.expiry = time.Now().Add(10 * time.Second)
		identity.authenticate = func(context.Context, *oauth2.Token) (*oauth2.Token, error) {
			return nil, &oauth2.RetrieveError{ErrorCode: code}
		}
		identity.mu.Unlock()
		native.renewSession()
	case "unreachable-at-expiry":
		identity.mu.Lock()
		identity.expiry = time.Now().Add(-time.Second)
		identity.mu.Unlock()
		native.renewSession()
	}
	select {
	case <-disconnected:
	case <-time.After(3 * time.Second):
		t.Fatal("session end did not close the facade request")
	}
	select {
	case reply := <-results:
		m.Update(reply)
		if m.investigation.report.InvocationID != "" || !strings.Contains(m.View().Content, "session ended") {
			t.Fatal("a result survived session end or the terminal hid the reason")
		}
	case <-time.After(time.Second):
		t.Fatal("session end did not complete client cancellation")
	}
}

func TestNativeDiagnosticsDismissedViewKeepsSameSessionRotation(t *testing.T) {
	m, fixture := investigationModel(t)
	identity := nativeIdentityForSelection(fixture)
	identity.profile.Issuer = "https://localhost:58425/realms/diag"
	identity.expiry = time.Now().Add(time.Second)
	entered, finish := make(chan struct{}), make(chan struct{})
	now := time.Now().Unix()
	claims, err := json.Marshal(map[string]any{
		"iss": identity.profile.Issuer, "aud": "openkubes-diagnostics", "azp": "ok2",
		"sub": identity.profile.Subject, "sid": identity.session, "iat": now, "exp": now + 60,
	})
	if err != nil {
		t.Fatal(err)
	}
	identity.authenticate = func(ctx context.Context, _ *oauth2.Token) (*oauth2.Token, error) {
		close(entered)
		select {
		case <-finish:
			return &oauth2.Token{AccessToken: "fixture." + base64.RawURLEncoding.EncodeToString(claims) + ".fixture",
				RefreshToken: "rotated-refresh"}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	ctx, endSession := context.WithCancel(t.Context())
	t.Cleanup(endSession)
	m.diagnostics = &nativeInvestigationClient{investigationHTTPS: &investigationHTTPS{identity: identity},
		nativeIdentity: identity, lifetime: ctx, endSession: endSession}
	cmd := m.startInvestigation()
	replies := make(chan tea.Msg, 1)
	go func() { replies <- cmd() }()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("refresh did not start")
	}
	m.Update(key(tea.KeyEscape))
	close(finish)
	select {
	case reply := <-replies:
		if _, request := m.Update(reply); request != nil || m.investigation != nil ||
			identity.session != fixture.binding.session || identity.token.RefreshToken != "rotated-refresh" {
			t.Fatal("dismissed view dispatched or lost the same-session rotation")
		}
	case <-time.After(time.Second):
		t.Fatal("session refresh did not settle")
	}
}
