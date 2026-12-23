package tui

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/openkubes/ok-fleet/internal/fleet"
	"github.com/openkubes/ok-fleet/internal/resource"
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
		name, subject        string
		cancel, switchTarget bool
	}{
		{name: "new session", subject: "approved-subject"},
		{name: "wrong subject", subject: "different-subject"},
		{name: "cancel after renewal", subject: "approved-subject", cancel: true},
		{name: "selection changes after renewal", subject: "approved-subject", switchTarget: true},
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
				"sid": "new-keycloak-session", "iat": now, "exp": now + 60,
			})
			if err != nil {
				t.Fatal(err)
			}
			token := "fixture." + base64.RawURLEncoding.EncodeToString(claims) + ".fixture"
			helper := filepath.Join(t.TempDir(), "oidc-helper")
			script := fmt.Sprintf("#!/bin/sh\ncat <<'EOF'\n{\"kind\":\"ExecCredential\",\"status\":{\"token\":%q}}\nEOF\n", token)
			if err := os.WriteFile(helper, []byte(script), 0o700); err != nil {
				t.Fatal(err)
			}
			identity := &nativeDiagnosticsIdentity{profile: profile, helper: helper, sub: profile.Subject,
				session: "old-keycloak-session", token: "expired-token", expiry: time.Now().Add(-time.Second)}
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
			m.diagnostics = &nativeInvestigationClient{investigationHTTPS: client, nativeIdentity: identity}
			prepared := m.startInvestigation()()
			m.Update(tea.WindowSizeMsg{Width: 100, Height: 36})
			if calls.Load() != 0 || !strings.Contains(m.View().Content, "Investigation in progress") {
				t.Fatal("renewal issued an investigation or lost the progress view")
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
			case tc.subject != profile.Subject:
				if request != nil || calls.Load() != 0 || !strings.Contains(m.View().Content, "sign-in could not be completed") {
					t.Fatal("rejected sign-in was not displayed or reached the facade")
				}
			default:
				if request == nil || m.investigation.binding.session != "new-keycloak-session" {
					t.Fatal("the investigation did not bind after renewal")
				}
				if _, err := identity.bearer(t.Context(), fixture.selection, old); err == nil {
					t.Fatal("the old binding obtained a token from the new session")
				}
				m.Update(request())
				if calls.Load() != 1 || !strings.Contains(m.View().Content, "CrashLoopBackOff") {
					t.Fatal("one authorized investigation did not complete")
				}
			}
		})
	}
}
