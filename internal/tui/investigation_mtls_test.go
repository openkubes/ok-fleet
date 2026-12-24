package tui

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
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
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/oauth2"
	"golang.org/x/sys/unix"
)

func TestNativeSharedMutualTLS(t *testing.T) {
	now := time.Now()
	backendCA := issueDeviceTestCertificate(t, nil, "", nil, now.Add(time.Hour))
	deviceCA := issueDeviceTestCertificate(t, nil, "", nil, now.Add(time.Hour))
	foreignCA := issueDeviceTestCertificate(t, nil, "", nil, now.Add(time.Hour))
	frontend := issueDeviceTestCertificate(t, backendCA, strings.TrimPrefix(nativeSharedOrigin, "https://"),
		[]x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, now.Add(time.Hour))
	valid := issueDeviceTestCertificate(t, deviceCA, "", []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}, now.Add(time.Hour))
	foreign := issueDeviceTestCertificate(t, foreignCA, "", []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}, now.Add(time.Hour))
	expired := issueDeviceTestCertificate(t, deviceCA, "", []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}, now.Add(-time.Minute))

	roots := x509.NewCertPool()
	roots.AddCert(backendCA.leaf)
	devices := x509.NewCertPool()
	devices.AddCert(deviceCA.leaf)
	_, fixture := investigationModel(t)
	identity := &fixtureInvestigationIdentity{selection: fixture.selection, binding: fixture.binding,
		token: func(context.Context) (string, error) { return "fixture-diagnostics-bearer", nil }}
	var reached, redirected atomic.Int32
	unrelated := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		redirected.Add(1)
	}))
	t.Cleanup(unrelated.Close)
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		arrivals := reached.Add(1)
		if len(r.TLS.VerifiedChains) == 0 || r.Header.Get("Authorization") != "Bearer fixture-diagnostics-bearer" {
			t.Error("device verification or the separate diagnostics bearer was missing")
		}
		if arrivals == 2 {
			http.Redirect(w, r, unrelated.URL, http.StatusTemporaryRedirect)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Invocation-Id", "inv-device-fixture")
		io.WriteString(w, investigationJSON)
	}))
	server.TLS = &tls.Config{Certificates: []tls.Certificate{frontend.tlsPair(t)},
		ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: devices}
	server.StartTLS()
	t.Cleanup(server.Close)

	for _, tc := range []struct {
		name      string
		device    *deviceTestCertificate
		setupFail bool
		allowed   bool
	}{
		{name: "missing", setupFail: true},
		{name: "expired", device: expired, setupFail: true},
		{name: "foreign CA", device: foreign},
		{name: "valid", device: valid, allowed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			profile := nativeDiagnosticsProfile{Origin: nativeSharedOrigin, Issuer: nativeSharedIssuer}
			if tc.device != nil {
				profile.ClientCertFile, profile.ClientKeyFile = tc.device.write(t)
			}
			client, err := newNativeInvestigationHTTPS(profile, roots, identity)
			if tc.setupFail {
				if err == nil {
					t.Fatal("invalid device credential loaded")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			transport := client.client.Transport.(*http.Transport)
			transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
				if addr != strings.TrimPrefix(nativeSharedOrigin, "https://")+":443" {
					t.Errorf("unexpected dial destination %q", addr)
					return nil, fmt.Errorf("unexpected diagnostics dial destination")
				}
				return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
			}
			t.Cleanup(client.client.CloseIdleConnections)
			_, err = client.investigate(t.Context(), fixture.selection, fixture.binding)
			if (err == nil) != tc.allowed {
				t.Fatalf("unexpected diagnosis transport result: %v", err)
			}
			if tc.allowed {
				if _, err = client.investigate(t.Context(), fixture.selection, fixture.binding); err == nil {
					t.Fatal("followed a cross-origin redirect")
				}
			}
		})
	}
	if reached.Load() != 2 || redirected.Load() != 0 {
		t.Fatal("invalid device or unrelated endpoint received a request")
	}

	oidc := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(r.TLS.PeerCertificates) != 0 {
			t.Error("the issuer received a diagnostics client certificate")
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"access_token":"issuer-fixture","token_type":"Bearer","refresh_token":"rotated"}`)
	}))
	oidc.TLS = &tls.Config{ClientAuth: tls.RequestClientCert, ClientCAs: devices}
	oidc.StartTLS()
	t.Cleanup(oidc.Close)
	oidcPath := filepath.Join(t.TempDir(), "issuer.pem")
	if err := os.WriteFile(oidcPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: oidc.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	certFile, keyFile := valid.write(t)
	browser, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	refresh, err := nativeTokenSource(nativeDiagnosticsProfile{Issuer: oidc.URL, IssuerCA: oidcPath,
		ClientCertFile: certFile, ClientKeyFile: keyFile, BrowserCommand: browser})
	if err != nil {
		t.Fatal(err)
	}
	token, err := refresh(t.Context(), &oauth2.Token{RefreshToken: "fixture-refresh"})
	if err != nil || token.RefreshToken != "rotated" {
		t.Fatalf("separate OIDC transport did not refresh: %v", err)
	}
}

func TestSharedDeviceKeyRejectsUnsafeFiles(t *testing.T) {
	now := time.Now()
	ca := issueDeviceTestCertificate(t, nil, "", nil, now.Add(time.Hour))
	device := issueDeviceTestCertificate(t, ca, "", []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}, now.Add(time.Hour))
	_, key := device.write(t)
	if _, err := readDeviceCredential(key); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(key, link); err != nil {
		t.Fatal(err)
	}
	fifo := filepath.Join(t.TempDir(), "pipe")
	if err := unix.Mkfifo(fifo, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(key, 0644); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{key, link, fifo} {
		if _, err := readDeviceCredential(path); err == nil {
			t.Fatal("group-readable key, symlink or FIFO was accepted")
		}
	}
}

type deviceTestCertificate struct {
	leaf *x509.Certificate
	key  *ecdsa.PrivateKey
}

func issueDeviceTestCertificate(t *testing.T, parent *deviceTestCertificate, dns string, eku []x509.ExtKeyUsage, expires time.Time) *deviceTestCertificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: "local mTLS fixture"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: expires, KeyUsage: x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true, ExtKeyUsage: eku}
	if dns != "" {
		template.DNSNames = []string{dns}
	}
	signingCert, signingKey := template, key
	if parent == nil {
		template.IsCA = true
		template.KeyUsage |= x509.KeyUsageCertSign
	} else {
		signingCert, signingKey = parent.leaf, parent.key
	}
	der, err := x509.CreateCertificate(rand.Reader, template, signingCert, &key.PublicKey, signingKey)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return &deviceTestCertificate{leaf: leaf, key: key}
}

func (c *deviceTestCertificate) tlsPair(t *testing.T) tls.Certificate {
	t.Helper()
	return tls.Certificate{Certificate: [][]byte{c.leaf.Raw}, PrivateKey: c.key, Leaf: c.leaf}
}

func (c *deviceTestCertificate) write(t *testing.T) (string, string) {
	t.Helper()
	dir := t.TempDir()
	cert, key := filepath.Join(dir, "client.pem"), filepath.Join(dir, "key.pem")
	der, err := x509.MarshalPKCS8PrivateKey(c.key)
	if err != nil {
		t.Fatal(err)
	}
	for path, entry := range map[string]*pem.Block{
		cert: {Type: "CERTIFICATE", Bytes: c.leaf.Raw},
		key:  {Type: "PRIVATE KEY", Bytes: der},
	} {
		if err := os.WriteFile(path, pem.EncodeToMemory(entry), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return cert, key
}
