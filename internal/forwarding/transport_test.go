package forwarding

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/openkubes/ok-fleet/internal/fleet"
	"github.com/openkubes/ok-fleet/internal/resource"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/httpstream"
	"k8s.io/apimachinery/pkg/util/httpstream/spdy"
	"k8s.io/apimachinery/pkg/util/portforward"
	loopback "k8s.io/client-go/tools/portforward"
)

func serveEcho(t *testing.T, w http.ResponseWriter, r *http.Request, expected, reply string) {
	t.Helper()
	upgrader := websocket.Upgrader{Subprotocols: []string{portforward.WebsocketsSPDYTunnelingPrefix + loopback.PortForwardProtocolV1Name}}
	ws, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		t.Errorf("upgrade: %v", err)
		return
	}
	raw := loopback.NewTunnelingConnection("loopback-fixture", ws)
	conn, err := spdy.NewServerConnection(raw, func(s httpstream.Stream, acknowledged <-chan struct{}) error {
		if s.Headers().Get(corev1.PortHeader) != expected {
			t.Errorf("unexpected remote port %s", s.Headers().Get(corev1.PortHeader))
			return fmt.Errorf("wrong fixture port")
		}
		go func() {
			select {
			case <-acknowledged:
			case <-t.Context().Done():
				return
			}
			defer s.Close()
			if s.Headers().Get(corev1.StreamType) == corev1.StreamTypeData {
				buf := make([]byte, 4)
				if _, err := io.ReadFull(s, buf); err == nil && string(buf) == "ping" {
					io.WriteString(s, reply)
				}
			}
		}()
		return nil
	})
	if err != nil {
		raw.Close()
		t.Errorf("SPDY fixture: %v", err)
		return
	}
	defer conn.Close()
	select {
	case <-conn.CloseChan():
	case <-t.Context().Done():
	}
}

func transportMaterial(s *httptest.Server, token string) fleet.Material {
	return fleet.Material{Server: s.URL, Token: token, Namespace: "ops",
		CA: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: s.Certificate().Raw})}
}

func serveTransportCluster(t *testing.T, name string) *httptest.Server {
	t.Helper()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/prefix/api/v1/namespaces/ops/pods/worker/portforward" ||
			r.Header.Get("Authorization") != "Bearer "+name || r.URL.RawQuery != "" {
			t.Errorf("unexpected stream route/account on cluster %s: %s %s", name, r.Method, r.URL)
			w.WriteHeader(403)
			return
		}
		serveEcho(t, w, r, "8080", name)
	}))
	t.Cleanup(server.Close)
	return server
}

func TestIndependentNativeForwardingAndCleanup(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	var manager Manager
	defer manager.Close()
	pod := resource.Key{UID: "uid", Namespace: "ops", Name: "worker"}
	ids := make([]uint64, 0, 2)
	for _, name := range []string{"cluster-one", "cluster-two"} {
		s := serveTransportCluster(t, name)
		m := transportMaterial(s, name)
		m.Server += "/prefix"
		id, err := manager.Start(ctx, Target{ID: fleet.ID{Source: name, Context: "shared"}, Cluster: name,
			Pod: pod, Resource: pod, Remote: 8080}, func(ctx context.Context, ready func(uint16)) error {
			return Run(ctx, m, pod, 0, 8080, ready)
		})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	sessions := waitStatuses(t, ctx, &manager, func(s []Status) bool { return len(s) == 2 && s[0].State == "Ready" && s[1].State == "Ready" })
	if sessions[0].Local == 0 || sessions[1].Local == 0 || sessions[0].Local == sessions[1].Local {
		t.Fatalf("bad local binds %+v", sessions)
	}
	for _, s := range sessions {
		verifyEcho(t, s)
	}
	manager.Stop(ids[0])
	waitStatuses(t, ctx, &manager, func(s []Status) bool { return s[0].State == "Stopped" && s[1].State == "Ready" })
	verifyEcho(t, sessions[1])
	manager.Close()
	for _, s := range sessions {
		conn, err := net.DialTimeout("tcp", net.JoinHostPort(s.Address, strconv.Itoa(int(s.Local))), 100*time.Millisecond)
		if err == nil {
			conn.Close()
			t.Fatalf("listener %d still accepting", s.Local)
		}
	}
}

func verifyEcho(t *testing.T, s Status) {
	t.Helper()
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(s.Address, strconv.Itoa(int(s.Local))), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(2 * time.Second))
	fmt.Fprint(conn, "ping")
	body := make([]byte, len(s.Cluster))
	if _, err := io.ReadFull(conn, body); err != nil || string(body) != s.Cluster {
		t.Errorf("wrong tunnel %s: %q, %v", s.Cluster, body, err)
	}
}

func waitStatuses(t *testing.T, ctx context.Context, m *Manager, ready func([]Status) bool) []Status {
	t.Helper()
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for {
		status := m.Snapshot()
		if ready(status) {
			return status
		}
		for _, s := range status {
			if s.State == "Failed" {
				t.Fatalf("forward failed: %+v", s)
			}
		}
		select {
		case <-ctx.Done():
			t.Fatalf("forward status timeout: %+v", status)
		case <-tick.C:
		}
	}
}

func TestNonForwardingErrorsAndBoundedHandshake(t *testing.T) {
	var sink atomic.Int32
	redirect := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { sink.Add(1) }))
	defer redirect.Close()
	pod := resource.Key{UID: "p1", Namespace: "ops", Name: "worker"}
	for _, tc := range []struct {
		name, want        string
		status            int
		timeout           time.Duration
		cancel, untrusted bool
	}{
		{name: "deny", want: "denied", status: 403},
		{name: "redirect", want: "redirect rejected", status: 302},
		{name: "cancel", want: "canceled", cancel: true},
		// An already-expired deadline makes the deadline path deterministic
		// instead of racing a stalled handshake against a wall-clock timeout
		// (which can fail the connect first on a slow/CI macOS runner).
		{name: "deadline", want: "deadline exceeded", timeout: -time.Second},
		{name: "TLS", want: "verification failed", untrusted: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			timeout := tc.timeout
			if timeout == 0 {
				timeout = time.Second
			}
			ctx, cancel := context.WithTimeout(t.Context(), timeout)
			defer cancel()
			api := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.cancel {
					cancel()
				}
				if tc.status != 0 {
					w.Header().Set("Location", redirect.URL)
					w.WriteHeader(tc.status)
					return
				}
				<-r.Context().Done()
			}))
			defer api.Close()
			m := transportMaterial(api, "fixture")
			if tc.untrusted {
				m.CA = nil
			}
			err := Run(ctx, m, pod, 0, 80, func(uint16) { t.Error("unexpected bind") })
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want %q, got %v", tc.want, err)
			}
		})
	}
	if sink.Load() != 0 {
		t.Fatal("the upgrade redirected")
	}
}

func TestNativeForwardingClientCertificate(t *testing.T) {
	pub, secret, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	certTemplate := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "forward-fixture"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	certDER, err := x509.CreateCertificate(rand.Reader, certTemplate, certTemplate, pub, secret)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(secret)
	if err != nil {
		t.Fatal(err)
	}
	cert := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certDER})
	key := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(cert) {
		t.Fatal("fixture certificate could not be loaded")
	}
	api := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.TLS == nil || len(r.TLS.PeerCertificates) != 1 ||
			r.TLS.PeerCertificates[0].Subject.CommonName != "forward-fixture" {
			t.Error("forwarding mixed or dropped client credentials")
			w.WriteHeader(403)
			return
		}
		serveEcho(t, w, r, "8080", "certificate")
	}))
	api.TLS = &tls.Config{ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: pool}
	api.StartTLS()
	defer api.Close()
	m := transportMaterial(api, "")
	m.Certificate, m.Key = cert, key
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	var manager Manager
	defer manager.Close()
	pod := resource.Key{UID: "uid", Namespace: "ops", Name: "worker"}
	_, err = manager.Start(ctx, Target{Cluster: "certificate", Pod: pod, Remote: 8080},
		func(ctx context.Context, ready func(uint16)) error { return Run(ctx, m, pod, 0, 8080, ready) })
	if err != nil {
		t.Fatal(err)
	}
	status := waitStatuses(t, ctx, &manager, func(s []Status) bool { return len(s) == 1 && s[0].State == "Ready" })
	verifyEcho(t, status[0])
}

func TestOccupiedLocalPortRollsBack(t *testing.T) {
	s := serveTransportCluster(t, "fixture")
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	bind, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer bind.Close()
	m := transportMaterial(s, "fixture")
	m.Server += "/prefix"
	err = Run(ctx, m, resource.Key{UID: "p1", Namespace: "ops", Name: "worker"}, uint16(bind.Addr().(*net.TCPAddr).Port), 8080,
		func(uint16) { t.Error("unexpected bind") })
	if err == nil || !strings.Contains(err.Error(), "unable to listen") {
		t.Fatalf("occupied port: %v", err)
	}
}

// Optional visual qualification starts two native loopback tunnel fixtures and
// delegates PTY capture to the same harness used for the other workflows.
func TestCaptureNativeForwarding(t *testing.T) {
	binary, output := os.Getenv("OKF_CAPTURE_BINARY"), os.Getenv("OKF_CAPTURE_OUTPUT")
	if binary == "" || output == "" {
		t.Skip("set OKF_CAPTURE_BINARY and OKF_CAPTURE_OUTPUT for the PTY capture")
	}
	home := t.TempDir()
	cert := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: httptestCertificate(t).Leaf.Raw})
	certPath := filepath.Join(home, "fixture.crt")
	if err := os.WriteFile(certPath, cert, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	var requests atomic.Int32
	var servers sync.WaitGroup
	makeServer := func(name string) *httptest.Server {
		s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != "GET" || r.Header.Get("Authorization") != "Bearer fixture-"+name {
				t.Errorf("unexpected fixture account/method %s", r.Method)
				w.WriteHeader(403)
				return
			}
			pod := `{"apiVersion":"v1","kind":"Pod","metadata":{"name":"worker","namespace":"ops","uid":"uid-1","labels":{"app":"demo"}},"status":{"phase":"Running"},"spec":{"containers":[{"name":"worker","ports":[{"name":"http","containerPort":8080,"protocol":"TCP"}]}]}}`
			switch r.URL.Path {
			case "/version":
				fmt.Fprint(w, `{"gitVersion":"v1.37.4"}`)
			case "/api/v1/nodes":
				fmt.Fprint(w, `{"apiVersion":"v1","kind":"NodeList","items":[]}`)
			case "/apis/apps/v1/deployments":
				fmt.Fprint(w, `{"apiVersion":"apps/v1","kind":"DeploymentList","items":[]}`)
			case "/api/v1/namespaces/ops/pods":
				fmt.Fprintf(w, `{"apiVersion":"v1","kind":"PodList","items":[%s]}`, pod)
			case "/api/v1/namespaces/ops/services":
				fmt.Fprint(w, `{"apiVersion":"v1","kind":"ServiceList","items":[{"metadata":{"namespace":"ops","name":"demo","uid":"svc-1"},"spec":{"type":"ClusterIP","selector":{"app":"demo"},"ports":[{"name":"http","port":80,"targetPort":"http","protocol":"TCP"}]}}]}`)
			case "/api/v1/namespaces/ops/services/demo":
				fmt.Fprint(w, `{"apiVersion":"v1","kind":"Service","metadata":{"namespace":"ops","name":"demo","uid":"svc-1"},"spec":{"type":"ClusterIP","selector":{"app":"demo"},"ports":[{"name":"http","port":80,"targetPort":"http","protocol":"TCP"}]}}`)
			case "/api/v1/namespaces/ops/pods/worker":
				fmt.Fprint(w, pod)
			case "/api/v1/namespaces/ops/pods/worker/portforward":
				requests.Add(1)
				servers.Add(1)
				defer servers.Done()
				serveEcho(t, w, r, "8080", name)
			default:
				w.WriteHeader(404)
			}
		}))
		t.Cleanup(s.Close)
		return s
	}
	a, b := makeServer("ok-infra"), makeServer("ok-ai")
	python := os.Getenv("OKF_CAPTURE_PYTHON")
	if python == "" {
		python = "python3"
	}
	cmd := exec.CommandContext(ctx, python, "../../scripts/capture-ux.py", "--binary", binary, "--output", output, "--font", os.Getenv("OKF_CAPTURE_FONT"),
		"--forward-fixtures", a.URL, b.URL, certPath)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	servers.Wait()
	if requests.Load() != 2 {
		t.Fatalf("expected two explicit tunnel upgrades, got %d", requests.Load())
	}
}

func httptestCertificate(t *testing.T) tls.Certificate {
	t.Helper()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(404) }))
	defer server.Close()
	return tls.Certificate{Leaf: server.Certificate()}
}
