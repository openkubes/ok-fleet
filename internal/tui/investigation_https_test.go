package tui

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openkubes/ok-fleet/internal/resource"

	tea "charm.land/bubbletea/v2"
)

type fixtureInvestigationIdentity struct {
	selection investigationSelection
	binding   investigationBinding
	released  atomic.Bool
	tokens    atomic.Int32
	token     func(context.Context) (string, error)
}

func (f *fixtureInvestigationIdentity) bind(selection investigationSelection) (investigationBinding, bool) {
	return f.binding, selection == f.selection && !f.released.Load()
}

func (f *fixtureInvestigationIdentity) bearer(ctx context.Context, _ investigationSelection, _ investigationBinding) (string, error) {
	f.tokens.Add(1)
	return f.token(ctx)
}

func fixtureInvestigationHTTPS(t *testing.T, model *investigationFixtureClient, server *httptest.Server) (*investigationHTTPS, *fixtureInvestigationIdentity) {
	t.Helper()
	identity := &fixtureInvestigationIdentity{
		selection: model.selection,
		binding:   model.binding,
		token: func(context.Context) (string, error) {
			return "test-native-credential", nil
		},
	}
	client, err := newInvestigationHTTPS(server.URL, server.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs, identity)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.client.CloseIdleConnections)
	return client, identity
}

func TestInvestigationHTTPSUsesExactOperationAndTarget(t *testing.T) {
	m, fixture := investigationModel(t)
	var calls atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var target investigationTarget
		if err := json.NewDecoder(r.Body).Decode(&target); err != nil || target != fixture.binding.target {
			t.Errorf("wrong target or malformed request: %v", err)
		}
		if r.Method != http.MethodPost || r.RequestURI != "/v1/investigate_workload" ||
			r.Header.Get("Authorization") != "Bearer test-native-credential" ||
			r.Header.Get("Content-Type") != "application/json" || r.Header.Get("Accept") != "application/json" {
			t.Error("unexpected diagnostics request")
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("X-Invocation-Id", "inv-fixture")
		io.WriteString(w, investigationJSON)
	}))
	t.Cleanup(server.Close)
	client, identity := fixtureInvestigationHTTPS(t, fixture, server)
	m.diagnostics = client
	m.Update(m.startInvestigation()())
	if calls.Load() != 1 || identity.tokens.Load() != 1 || !strings.Contains(m.View().Content, "CrashLoopBackOff") {
		t.Fatal("single authorized HTTPS request did not reach the report screen")
	}
	cross := fixture.selection
	cross.fleet = m.fleetRows[1].ID
	if _, err := client.investigate(t.Context(), cross, fixture.binding); err == nil ||
		calls.Load() != 1 || identity.tokens.Load() != 1 {
		t.Fatal("wrong-cluster selection reached credential or network access")
	}
}

func TestInvestigationHTTPSRejectsUnqualifiedRoute(t *testing.T) {
	_, fixture := investigationModel(t)
	var calls atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls.Add(1) }))
	t.Cleanup(server.Close)
	client, identity := fixtureInvestigationHTTPS(t, fixture, server)
	roots := client.client.Transport.(*http.Transport).TLSClientConfig.RootCAs
	if client.client.Transport.(*http.Transport).Proxy != nil {
		t.Fatal("the dedicated transport uses a proxy")
	}
	for _, origin := range []string{"http://127.0.0.1", server.URL + "/another-path", server.URL + "?token=other", server.URL + "#fragment", "https://user:pass@127.0.0.1"} {
		if _, err := newInvestigationHTTPS(origin, roots, identity); err == nil {
			t.Error("accepted a non-origin or non-HTTPS route")
		}
	}
	for _, test := range []struct {
		origin string
		roots  *x509.CertPool
	}{
		{server.URL, x509.NewCertPool()},
		{strings.Replace(server.URL, "127.0.0.1", "localhost", 1), roots},
	} {
		client, err := newInvestigationHTTPS(test.origin, test.roots, identity)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(client.client.CloseIdleConnections)
		if _, err := client.investigate(t.Context(), fixture.selection, fixture.binding); err == nil {
			t.Error("accepted an untrusted CA or mismatched hostname")
		}
	}
	if calls.Load() != 0 {
		t.Fatal("authorization header was sent through an unverified TLS peer")
	}
}

func TestInvestigationHTTPSRejectsRedirectAndOversize(t *testing.T) {
	_, fixture := investigationModel(t)
	var calls atomic.Int32
	sink := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls.Add(1) }))
	t.Cleanup(sink.Close)
	for name, handler := range map[string]http.HandlerFunc{
		"redirect": func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, sink.URL, http.StatusTemporaryRedirect)
		},
		"oversize streaming body": func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("X-Invocation-Id", "inv-fixture")
			w.(http.Flusher).Flush()
			io.WriteString(w, strings.Repeat("x", maxInvestigationResponse+1))
		},
		"ambiguous invocation": func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Add("X-Invocation-Id", "inv-fixture")
			w.Header().Add("X-Invocation-Id", "inv-other")
			io.WriteString(w, investigationJSON)
		},
	} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewTLSServer(handler)
			t.Cleanup(server.Close)
			client, identity := fixtureInvestigationHTTPS(t, fixture, server)
			if _, err := client.investigate(t.Context(), fixture.selection, fixture.binding); err == nil || identity.tokens.Load() != 1 {
				t.Fatal("expected a single rejected attempt")
			}
		})
	}
	if calls.Load() != 0 {
		t.Fatal("redirect destination received a request")
	}
}

func TestInvestigationHTTPSWithholdsRevokedOrUnavailableCredential(t *testing.T) {
	_, fixture := investigationModel(t)
	var calls atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls.Add(1) }))
	t.Cleanup(server.Close)
	for _, name := range []string{"unavailable", "revoked while obtaining", "invalid header characters"} {
		t.Run(name, func(t *testing.T) {
			client, identity := fixtureInvestigationHTTPS(t, fixture, server)
			identity.token = func(context.Context) (string, error) {
				switch name {
				case "unavailable":
					return "", errors.New("test upstream details")
				case "revoked while obtaining":
					identity.released.Store(true)
					return "test-native-credential", nil
				default:
					return "test token\r\nX-Test: value", nil
				}
			}
			if _, err := client.investigate(t.Context(), fixture.selection, fixture.binding); err == nil ||
				strings.Contains(err.Error(), "upstream details") || identity.tokens.Load() != 1 {
				t.Fatal("credential was not withheld safely")
			}
		})
	}
	if calls.Load() != 0 {
		t.Fatal("credential failure reached endpoint")
	}
}

func TestInvestigationHTTPSCancelReachesServer(t *testing.T) {
	m, fixture := investigationModel(t)
	arrived := make(chan struct{})
	ended := make(chan error, 1)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		close(arrived)
		select {
		case <-r.Context().Done():
			ended <- nil
		case <-time.After(4 * time.Second):
			ended <- fmt.Errorf("request context was not cancelled")
		}
	}))
	t.Cleanup(server.Close)
	client, _ := fixtureInvestigationHTTPS(t, fixture, server)
	m.diagnostics = client
	command := m.startInvestigation()
	replies := make(chan tea.Msg, 1)
	go func() { replies <- command() }()
	select {
	case <-arrived:
	case <-time.After(4 * time.Second):
		t.Fatal("request did not reach HTTPS fixture")
	}
	m.Update(key(tea.KeyEscape))
	select {
	case err := <-ended:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("HTTPS fixture did not settle")
	}
	select {
	case reply := <-replies:
		m.Update(reply)
	case <-time.After(4 * time.Second):
		t.Fatal("client request did not settle")
	}
	if m.investigation != nil || m.screen != dashboard {
		t.Fatal("cancelled result remained visible")
	}
}

func TestInvestigationHTTPSDoesNotPublishAfterIdentityRevocation(t *testing.T) {
	m, fixture := investigationModel(t)
	arrived := make(chan struct{})
	proceed := make(chan struct{})
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(arrived)
		select {
		case <-proceed:
		case <-time.After(4 * time.Second):
			http.Error(w, "fixture did not receive confirmation", 500)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Invocation-Id", "inv-fixture")
		io.WriteString(w, investigationJSON)
	}))
	t.Cleanup(server.Close)
	client, identity := fixtureInvestigationHTTPS(t, fixture, server)
	m.diagnostics = client
	command := m.startInvestigation()
	replies := make(chan tea.Msg, 1)
	go func() { replies <- command() }()
	select {
	case <-arrived:
	case <-time.After(4 * time.Second):
		t.Fatal("request did not reach HTTPS fixture")
	}
	identity.released.Store(true)
	close(proceed)
	select {
	case msg := <-replies:
		reply := msg.(investigationReply)
		if reply.err == nil || reply.response.invocationID != "" {
			t.Fatal("transport passed a response after identity loss")
		}
		m.Update(reply)
	case <-time.After(4 * time.Second):
		t.Fatal("client request did not settle")
	}
	if m.investigation != nil || m.screen != dashboard || strings.Contains(m.View().Content, "CrashLoopBackOff") {
		t.Fatal("UI retained the revoked identity's result")
	}
}

func TestInvestigationHTTPSBindsDeploymentAndSessionEpoch(t *testing.T) {
	_, fixture := investigationModel(t)
	var calls atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		calls.Add(1)
	}))
	t.Cleanup(server.Close)

	client, identity := fixtureInvestigationHTTPS(t, fixture, server)
	service := fixture.selection
	service.kind = resource.Services
	identity.selection = service
	if _, err := client.investigate(t.Context(), service, fixture.binding); err == nil || identity.tokens.Load() != 0 {
		t.Fatal("a Service reached credential acquisition")
	}

	identity.selection = fixture.selection
	identity.token = func(context.Context) (string, error) {
		identity.binding.session = "different-session-epoch"
		return "test-native-credential", nil
	}
	if _, err := client.investigate(t.Context(), fixture.selection, fixture.binding); err == nil ||
		identity.tokens.Load() != 1 || calls.Load() != 0 {
		t.Fatal("an otherwise identical binding from a different session reached HTTPS")
	}
}
