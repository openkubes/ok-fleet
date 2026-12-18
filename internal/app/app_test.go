package app_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"maps"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openkubes/ok-fleet/internal/app"
	"github.com/openkubes/ok-fleet/internal/fleet"
	"github.com/openkubes/ok-fleet/internal/kube"
	"github.com/openkubes/ok-fleet/internal/metrics"
	"github.com/openkubes/ok-fleet/internal/resource"
)

type observation struct {
	method, path, account, cert string
}

func observe(r *http.Request) observation {
	o := observation{method: r.Method, path: r.URL.Path, account: r.Header.Get("Authorization")}
	if r.TLS != nil && len(r.TLS.PeerCertificates) != 0 {
		o.cert = r.TLS.PeerCertificates[0].Subject.CommonName
	}
	return o
}

func writeVersion(w http.ResponseWriter) { fmt.Fprint(w, `{"gitVersion":"v1.37.4+fixture"}`) }

func write(t *testing.T, path string, body []byte) {
	t.Helper()
	if err := os.WriteFile(path, body, 0600); err != nil {
		t.Fatal(err)
	}
}

func withSource(t *testing.T, dir, file, endpoint string, ca []byte, auth string) string {
	t.Helper()
	path := filepath.Join(dir, file)
	if len(ca) != 0 {
		caFile := file + ".ca.pem"
		write(t, filepath.Join(dir, caFile), ca)
		endpoint += "\n    certificate-authority: " + caFile
	}
	write(t, path, fmt.Appendf(nil, `apiVersion: v1
kind: Config
clusters:
- name: c
  cluster:
    server: %s
users:
- name: viewer
  user:
%s
contexts:
- name: shared
  context: {cluster: c, user: viewer, namespace: ops}
current-context: elsewhere
`, endpoint, auth))
	return path
}

func serverCA(s *httptest.Server) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: s.Certificate().Raw})
}

type inventoryItem struct {
	hash [32]byte
	mode os.FileMode
}

func inventory(t *testing.T, dir string) map[string]inventoryItem {
	t.Helper()
	out := make(map[string]inventoryItem)
	files, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		info, err := file.Info()
		if err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(filepath.Join(dir, file.Name()))
		if err != nil {
			t.Fatal(err)
		}
		out[file.Name()] = inventoryItem{hash: sha256.Sum256(b), mode: info.Mode()}
	}
	return out
}

func discover(t *testing.T, files ...string) *app.Catalog {
	t.Helper()
	catalog, err := app.New(fleet.Inputs{Files: files}).Discover(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(catalog.Issues()) != 0 || len(catalog.Search("")) != len(files) {
		t.Fatalf("unexpected discovery issues: %+v", catalog.Issues())
	}
	return catalog
}

func openSession(t *testing.T, catalog *app.Catalog, entry fleet.Entry) *app.Session {
	t.Helper()
	s, err := catalog.OpenSession(t.Context(), entry)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

func TestDiscoveryAndIsolatedStaticCredentials(t *testing.T) {
	dir := t.TempDir()
	tokenRequests, certRequests := make(chan observation, 8), make(chan observation, 8)
	tokenServer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tokenRequests <- observe(r)
		writeVersion(w)
	}))
	t.Cleanup(tokenServer.Close)
	mtls := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		certRequests <- observe(r)
		writeVersion(w)
	}))
	mtls.TLS = &tls.Config{ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: clientCertificate(t, dir)}
	mtls.StartTLS()
	t.Cleanup(mtls.Close)

	tokenFile := withSource(t, dir, "a.yaml", tokenServer.URL+"/api-prefix", serverCA(tokenServer), "    token: token-A")
	certFile := withSource(t, dir, "b.yaml", mtls.URL, serverCA(mtls), "    client-certificate: viewer.crt\n    client-key: viewer.key")
	write(t, filepath.Join(dir, "token.txt"), []byte(" token-C\n"))
	secondTokenFile := withSource(t, dir, "c.yaml", tokenServer.URL+"/api-prefix", serverCA(tokenServer), "    tokenFile: token.txt")
	baseline := inventory(t, dir)
	catalog := discover(t, tokenFile, certFile, secondTokenFile)
	entries := catalog.Search("shared")
	if len(entries) != 3 || len(tokenRequests)+len(certRequests) != 0 {
		t.Fatal("discovery lost duplicate contexts or contacted an endpoint")
	}
	for _, e := range entries {
		if !e.Duplicate {
			t.Fatal("repeated context name not marked")
		}
	}
	sessions := make([]*app.Session, 0, len(entries))
	for _, e := range entries {
		sessions = append(sessions, openSession(t, catalog, e))
	}
	if len(tokenRequests)+len(certRequests) != 0 {
		t.Fatal("static credential setup contacted an endpoint")
	}
	for i, s := range sessions {
		result, err := s.Probe(t.Context())
		if err != nil || result.State != kube.Responded || result.Version != "v1.37.4+fixture" {
			t.Fatalf("probe %d = %+v, %v", i, result, err)
		}
	}
	if len(tokenRequests) != 2 || len(certRequests) != 1 {
		t.Fatalf("unexpected request counts: %d token, %d mTLS", len(tokenRequests), len(certRequests))
	}
	for _, want := range []string{"Bearer token-A", "Bearer token-C"} {
		o := <-tokenRequests
		if o.method != http.MethodGet || o.path != "/api-prefix/version" || o.account != want || o.cert != "" {
			t.Fatal("token probe used the wrong method, route or account")
		}
	}
	o := <-certRequests
	if o.method != http.MethodGet || o.path != "/version" || o.account != "" || o.cert != "fixture-viewer" {
		t.Fatal("mTLS probe used the wrong method, route or certificate")
	}
	after := inventory(t, dir)
	if len(after) != len(baseline) {
		t.Fatal("fixture directory inventory changed")
	}
	for name, old := range baseline {
		if after[name] != old {
			t.Fatalf("file hash or mode changed: %s", name)
		}
	}
	t.Log("three same-name targets, two token accounts on one origin, one mTLS account, only GET version, unchanged fixture hashes and modes")
}

func clientCertificate(t *testing.T, dir string) *x509.CertPool {
	t.Helper()
	now := time.Now()
	caPub, caKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	root := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "fixture-client-ca"}, IsCA: true,
		BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour),
	}
	caDER, err := x509.CreateCertificate(rand.Reader, root, root, caPub, caKey)
	if err != nil {
		t.Fatal(err)
	}
	ca, err := x509.ParseCertificate(caDER)
	if err != nil {
		t.Fatal(err)
	}
	certPub, certKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cert := &x509.Certificate{
		SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "fixture-viewer"},
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}, KeyUsage: x509.KeyUsageDigitalSignature,
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour),
	}
	certDER, err := x509.CreateCertificate(rand.Reader, cert, ca, certPub, caKey)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(certKey)
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "viewer.crt"), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certDER}))
	write(t, filepath.Join(dir, "viewer.key"), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}))
	pool := x509.NewCertPool()
	pool.AddCert(ca)
	return pool
}

func TestChangeInvalidatesCatalogAndOpenSession(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		writeVersion(w)
	}))
	t.Cleanup(server.Close)
	dir := t.TempDir()
	path := withSource(t, dir, "fixture.yaml", server.URL, serverCA(server), "    token: original")
	baseline := inventory(t, dir)
	catalog := discover(t, path)
	e := catalog.Search("")[0]
	session := openSession(t, catalog, e)
	withSource(t, dir, "fixture.yaml", server.URL, serverCA(server), "    token: changed")
	if _, err := catalog.OpenSession(t.Context(), e); !errors.Is(err, fleet.ErrChanged) {
		t.Fatalf("open accepted an outdated source revision: %v", err)
	}
	if _, err := session.Probe(t.Context()); !errors.Is(err, fleet.ErrChanged) {
		t.Fatalf("outdated session result = %v", err)
	}
	if _, err := session.Probe(t.Context()); !errors.Is(err, context.Canceled) {
		t.Fatalf("invalidated session remained usable: %v", err)
	}
	if requests.Load() != 0 {
		t.Fatal("an outdated revision made a request")
	}
	withSource(t, dir, "fixture.yaml", server.URL, serverCA(server), "    token: original")
	if restored := inventory(t, dir); !maps.Equal(baseline, restored) {
		t.Fatal("edited fixture was not restored")
	}
}

func TestChangedRevisionDiscardsInFlightResult(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		select {
		case <-release:
			writeVersion(w)
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(server.Close)
	dir := t.TempDir()
	path := withSource(t, dir, "fixture.yaml", server.URL, serverCA(server), "    token: original")
	baseline := inventory(t, dir)
	catalog := discover(t, path)
	session := openSession(t, catalog, catalog.Search("")[0])
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	finished := make(chan error, 1)
	go func() {
		_, err := session.Probe(ctx)
		finished <- err
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("fixture probe did not start")
	}
	withSource(t, dir, "fixture.yaml", server.URL, serverCA(server), "    token: replacement")
	close(release)
	if err := <-finished; !errors.Is(err, fleet.ErrChanged) {
		t.Fatalf("outdated API response was accepted: %v", err)
	}
	withSource(t, dir, "fixture.yaml", server.URL, serverCA(server), "    token: original")
	if !maps.Equal(baseline, inventory(t, dir)) {
		t.Fatal("edited fixture was not restored")
	}
}

func TestVersionResponseClassificationAndNoRedirect(t *testing.T) {
	var destinationCalls atomic.Int32
	destination := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		destinationCalls.Add(1)
		writeVersion(w)
	}))
	t.Cleanup(destination.Close)
	var badRequests atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || !strings.HasSuffix(r.URL.Path, "/version") || r.URL.RawQuery != "" {
			badRequests.Add(1)
		}
		switch r.URL.Path {
		case "/redirect/version":
			http.Redirect(w, r, destination.URL+"/version", http.StatusFound)
		case "/local-redirect/version":
			http.Redirect(w, r, "/should-not-follow/version", http.StatusTemporaryRedirect)
		case "/auth/version":
			w.WriteHeader(401)
		case "/denied/version":
			w.WriteHeader(403)
		case "/throttled/version":
			w.WriteHeader(429)
		case "/failed/version":
			w.WriteHeader(503)
		case "/excess/version":
			fmt.Fprint(w, strings.Repeat("x", 70<<10))
		default:
			badRequests.Add(1)
			writeVersion(w)
		}
	}))
	t.Cleanup(server.Close)
	dir := t.TempDir()
	cases := map[string]kube.State{
		"redirect": kube.Redirect, "local-redirect": kube.Redirect,
		"auth": kube.Unauthorized, "denied": kube.Forbidden, "throttled": kube.Throttled,
		"failed": kube.Unavailable, "excess": kube.Unexpected, "untrusted-tls": kube.TLSRejected,
	}
	for name, expected := range cases {
		t.Run(name, func(t *testing.T) {
			var ca []byte
			if name != "untrusted-tls" {
				ca = serverCA(server)
			}
			path := withSource(t, dir, name+".yaml", server.URL+"/"+name, ca, "    token: fixture")
			c := discover(t, path)
			res, err := openSession(t, c, c.Search("")[0]).Probe(t.Context())
			if err != nil || res.State != expected {
				t.Fatalf("state %+v, %v; want %s", res, err, expected)
			}
		})
	}
	if destinationCalls.Load() != 0 || badRequests.Load() != 0 {
		t.Fatal("a request escaped its exact read-only route or followed a redirect")
	}
}

func TestFleetBudgetWithStalledTarget(t *testing.T) {
	started := make(chan struct{})
	exited := make(chan struct{})
	var active, maxActive, bad atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		concurrent := active.Add(1)
		defer active.Add(-1)
		for peak := maxActive.Load(); concurrent > peak && !maxActive.CompareAndSwap(peak, concurrent); peak = maxActive.Load() {
		}
		prefix := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/"), "/version")
		if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer "+prefix || r.URL.RawQuery != "" {
			bad.Add(1)
		}
		if prefix == "stalled" {
			close(started)
			<-r.Context().Done()
			close(exited)
			return
		}
		time.Sleep(45 * time.Millisecond)
		writeVersion(w)
	}))
	t.Cleanup(server.Close)
	dir := t.TempDir()
	var files []string
	for i := range 11 {
		route := "stalled"
		if i != 0 {
			route = fmt.Sprintf("ready-%02d", i)
		}
		files = append(files, withSource(t, dir, fmt.Sprintf("%02d.yaml", i),
			server.URL+"/"+route, serverCA(server), "    token: "+route))
	}
	catalog := discover(t, files...)
	entries := catalog.Search("")
	sessions := make([]*app.Session, 0, len(entries))
	for _, e := range entries {
		sessions = append(sessions, openSession(t, catalog, e))
	}
	ctx, cancel := context.WithTimeout(t.Context(), 11*time.Second)
	defer cancel()
	stalled := make(chan kube.State, 1)
	start := time.Now()
	go func() {
		result, _ := sessions[0].Probe(ctx)
		stalled <- result.State
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("stalled fixture did not start")
	}
	type measured struct {
		result kube.Result
		err    error
		at     time.Duration
	}
	results := make(chan measured, 10)
	var wg sync.WaitGroup
	for _, session := range sessions[1:] {
		wg.Go(func() {
			result, err := session.Probe(ctx)
			results <- measured{result, err, time.Since(start)}
		})
	}
	wg.Wait()
	close(results)
	count, first, last := 0, 10*time.Second, time.Duration(0)
	for r := range results {
		if r.err != nil || r.result.State != kube.Responded {
			t.Fatalf("healthy fixture result: %+v", r)
		}
		first, last, count = min(first, r.at), max(last, r.at), count+1
	}
	if count != 10 || first > 2*time.Second || last > 10*time.Second {
		t.Fatalf("healthy fixture budget: %d, first %v, last %v", count, first, last)
	}
	if state := <-stalled; state != kube.TimedOut || time.Since(start) > 6*time.Second {
		t.Fatalf("stalled fixture = %s after %v", state, time.Since(start))
	}
	select {
	case <-exited:
	case <-ctx.Done():
		t.Fatal("server did not observe cancellation")
	}
	if bad.Load() != 0 || maxActive.Load() > 4 || maxActive.Load() < 2 {
		t.Fatalf("unexpected egress or concurrency: bad=%d, peak=%d", bad.Load(), maxActive.Load())
	}
	// The stalled handler decrements on return, after signalling cancellation.
	wait := time.NewTimer(time.Second)
	defer wait.Stop()
	for active.Load() != 0 {
		select {
		case <-wait.C:
			t.Fatal("in-flight handler count failed to return to baseline")
		default:
			time.Sleep(time.Millisecond)
		}
	}
	t.Logf("%d responsive fixtures, first %v, last %v, stalled %v, peak %d, in-flight restored to 0",
		count, first.Round(time.Millisecond), last.Round(time.Millisecond), time.Since(start).Round(time.Millisecond), maxActive.Load())
}

func TestOfflineEndpointAndCancelledSession(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	endpoint := "https://" + listener.Addr().String()
	listener.Close()
	p := withSource(t, t.TempDir(), "offline.yaml", endpoint, nil, "    token: fixture")
	c := discover(t, p)
	s := openSession(t, c, c.Search("")[0])
	if result, err := s.Probe(t.Context()); err != nil || result.State != kube.Offline {
		t.Fatalf("closed listener result %+v, %v", result, err)
	}
	s.Close()
	if _, err := s.Probe(t.Context()); !errors.Is(err, context.Canceled) {
		t.Fatalf("closed session was not cancelled: %v", err)
	}
}

func TestHealthReadsBoundedPagesAcrossNamespaces(t *testing.T) {
	var seen []string
	var lock sync.Mutex
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lock.Lock()
		seen = append(seen, r.Method+" "+r.URL.RequestURI())
		lock.Unlock()
		switch r.URL.Path {
		case "/prefix/version":
			writeVersion(w)
		case "/prefix/api/v1/nodes":
			if r.URL.Query().Get("continue") == "" {
				fmt.Fprint(w, `{"kind":"NodeList","apiVersion":"v1","metadata":{"continue":"page+2="},"items":[{"metadata":{"uid":"n1"},"status":{"conditions":[{"type":"Ready","status":"False"}]}}]}`)
			} else {
				fmt.Fprint(w, `{"kind":"NodeList","apiVersion":"v1","items":[{"metadata":{"uid":"n2"},"status":{"conditions":[{"type":"Ready","status":"True"}]}}]}`)
			}
		case "/prefix/apis/apps/v1/deployments":
			fmt.Fprint(w, `{"kind":"DeploymentList","apiVersion":"apps/v1","items":[{"metadata":{"uid":"d1","namespace":"ops","generation":2},"spec":{"replicas":0}},{"metadata":{"uid":"d2","namespace":"cert-manager","generation":2},"spec":{"replicas":2},"status":{"observedGeneration":1,"availableReplicas":2}}]}`)
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(s.Close)
	path := withSource(t, t.TempDir(), "target.yaml", s.URL+"/prefix", serverCA(s), "    token: fixture")
	c := discover(t, path)
	session := openSession(t, c, c.Search("")[0])
	sum, err := session.Summary(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !sum.Nodes.Complete() || sum.Nodes.Good != 1 || sum.Nodes.Bad != 1 ||
		sum.Deployments.Stale != 1 || sum.Deployments.ScaledToZero != 1 || sum.Deployments.Complete() {
		t.Fatalf("unexpected evidence %+v", sum)
	}
	want := []string{"GET /prefix/version", "GET /prefix/api/v1/nodes?limit=250",
		"GET /prefix/api/v1/nodes?continue=page%2B2%3D&limit=250",
		"GET /prefix/apis/apps/v1/deployments?limit=250"}
	lock.Lock()
	defer lock.Unlock()
	if strings.Join(seen, "|") != strings.Join(want, "|") {
		t.Fatalf("request envelope = %v", seen)
	}
}

func TestResourceExplorerScopesAndSafeProjection(t *testing.T) {
	var lock sync.Mutex
	var requests []string
	var revision atomic.Bool
	const pod = `{"metadata":{"name":"worker","uid":"p1","namespace":"ops","annotations":{"token":"opaque-marker"}},"spec":{"nodeName":"node-one","containers":[{"name":"app","env":[{"name":"TOKEN","value":"opaque-marker"}],"command":["opaque-marker"]}]},"status":{"phase":"Running","containerStatuses":[{"name":"app","ready":true,"restartCount":2,"state":{"running":{"startedAt":"2026-01-01T00:00:00Z"}}}]}}`
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lock.Lock()
		requests = append(requests, r.Method+" "+r.URL.RequestURI())
		lock.Unlock()
		if r.Header.Get("Authorization") != "Bearer fixture" {
			w.WriteHeader(401)
			return
		}
		switch r.URL.RequestURI() {
		case "/api/v1/namespaces/ops/pods?limit=250":
			fmt.Fprintf(w, `{"kind":"PodList","apiVersion":"v1","items":[%s]}`, pod)
		case "/api/v1/namespaces/ops/pods/worker":
			raw := pod
			if revision.Load() {
				raw = strings.ReplaceAll(raw, "p1", "p2")
			}
			fmt.Fprint(w, strings.Replace(raw, "{", `{"kind":"Pod","apiVersion":"v1",`, 1))
		case "/api/v1/pods?limit=250":
			w.WriteHeader(403)
		case "/api/v1/nodes?limit=250":
			fmt.Fprint(w, `{"kind":"NodeList","apiVersion":"v1","items":[{"metadata":{"uid":"n1","name":"node-one"},"status":{"conditions":[{"type":"Ready","status":"True"}]}}]}`)
		case "/apis/apps/v1/namespaces/ops/deployments?limit=250":
			fmt.Fprint(w, `{"kind":"DeploymentList","apiVersion":"apps/v1","items":[{"metadata":{"uid":"d1","name":"worker","namespace":"ops","generation":2},"spec":{"replicas":1},"status":{"availableReplicas":1,"observedGeneration":2}}]}`)
		case "/api/v1/namespaces/ops/services?limit=250":
			fmt.Fprint(w, `{"kind":"ServiceList","apiVersion":"v1","items":[{"metadata":{"uid":"s1","name":"worker","namespace":"ops"},"spec":{"type":"ClusterIP","clusterIP":"10.1.0.2","ports":[{"port":80,"protocol":"TCP"}]}}]}`)
		case "/api/v1/namespaces?limit=250":
			fmt.Fprint(w, `{"kind":"NamespaceList","apiVersion":"v1","items":[{"metadata":{"uid":"ns1","name":"ops"},"status":{"phase":"Active"}}]}`)
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(server.Close)
	path := withSource(t, t.TempDir(), "target.yaml", server.URL, serverCA(server), "    token: fixture")
	c := discover(t, path)
	if len(requests) != 0 {
		t.Fatal("discovery sent an API request")
	}
	session := openSession(t, c, c.Search("")[0])
	ns := resource.Scope{Namespace: "ops"}
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	for _, kind := range []resource.Kind{resource.Pods, resource.Nodes, resource.Deployments, resource.Services, resource.Namespaces} {
		collection := resource.Collection{Kind: kind}
		out, err := session.Inventory(ctx, collection, ns)
		if err != nil || out.State != kube.Responded || len(out.Objects) != 1 {
			t.Fatalf("%s list: %+v %v", kind, out, err)
		}
		if kind == resource.Pods {
			o := out.Objects[0]
			d, err := session.Object(ctx, collection, o.Key)
			if err != nil || d.State != kube.Responded || len(d.Object.Containers) != 1 ||
				d.Object.Containers[0].Restarts != 2 || strings.Contains(fmt.Sprint(d), "opaque-marker") {
				t.Fatalf("pod detail did not project safe structured data: %+v %v", d, err)
			}
			revision.Store(true)
			stale, err := session.Object(ctx, collection, o.Key)
			if err != nil || stale.State != kube.Replaced {
				t.Fatalf("replacement was shown as old object: %+v %v", stale, err)
			}
			all, err := session.Inventory(ctx, collection, resource.Scope{})
			if err != nil || all.State != kube.Forbidden {
				t.Fatalf("all-namespace rejection: %+v %v", all, err)
			}
		}
	}
	lock.Lock()
	defer lock.Unlock()
	if len(requests) != 8 {
		t.Fatalf("expected eight read requests, got %v", requests)
	}
	for _, request := range requests {
		if !strings.HasPrefix(request, "GET ") {
			t.Fatalf("unexpected method %s", request)
		}
	}
}

func TestCRDCatalogAndMetadataOnlyInstances(t *testing.T) {
	allowed := resource.CustomKey{Group: "fleet.example.test", Version: "v1", Plural: "widgets", Namespaced: true}
	var seen atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen.Add(1)
		switch r.URL.RequestURI() {
		case "/apis/apiextensions.k8s.io/v1/customresourcedefinitions?limit=250":
			fmt.Fprint(w, `{"kind":"CustomResourceDefinitionList","apiVersion":"apiextensions.k8s.io/v1","items":[{"metadata":{"name":"widgets.fleet.example.test","uid":"crd1"},"spec":{"group":"fleet.example.test","scope":"Namespaced","names":{"kind":"Widget","plural":"widgets"},"versions":[{"name":"v1","served":true},{"name":"v2","served":true},{"name":"v0","served":false}]}}]}`)
		case "/apis/fleet.example.test/v1/namespaces/ops/widgets?limit=250":
			fmt.Fprint(w, `{"kind":"WidgetList","apiVersion":"fleet.example.test/v1","items":[{"metadata":{"name":"demo","uid":"w1","namespace":"ops","annotations":{"key":"hide-this"}},"spec":{"sensitive":"hide-this"}}]}`)
		case "/apis/fleet.example.test/v1/namespaces/ops/widgets/demo":
			fmt.Fprint(w, `{"kind":"Widget","apiVersion":"fleet.example.test/v1","metadata":{"name":"demo","uid":"w1","namespace":"ops"},"status":{"sensitive":"hide-this"}}`)
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(server.Close)
	path := withSource(t, t.TempDir(), "target.yaml", server.URL, serverCA(server), "    token: fixture")
	c, err := app.New(fleet.Inputs{Files: []string{path}, Custom: []resource.CustomKey{allowed}}).Discover(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	session := openSession(t, c, c.Search("")[0])
	crds, err := session.Inventory(t.Context(), resource.Collection{Kind: resource.Definitions}, resource.Scope{})
	if err != nil || crds.State != kube.Responded || len(crds.Objects) != 1 || len(crds.Objects[0].Customs) != 2 {
		t.Fatalf("unexpected CRD catalog %+v %v", crds, err)
	}
	active, blocked := crds.Objects[0].Customs[0], crds.Objects[0].Customs[1]
	if !active.Allowed || blocked.Allowed {
		t.Fatal("served custom versions were not intersected with policy")
	}
	blocked.Allowed = true
	noRead, err := session.Inventory(t.Context(), resource.Collection{Kind: resource.Custom, Custom: blocked}, resource.Scope{Namespace: "ops"})
	if err != nil || noRead.State != kube.Forbidden || seen.Load() != 1 {
		t.Fatal("unapproved custom resource reached the server")
	}
	collection := resource.Collection{Kind: resource.Custom, Custom: active}
	list, err := session.Inventory(t.Context(), collection, resource.Scope{Namespace: "ops"})
	if err != nil || list.State != kube.Responded || len(list.Objects) != 1 || strings.Contains(fmt.Sprint(list), "hide-this") {
		t.Fatalf("custom projection %+v %v", list, err)
	}
	details, err := session.Object(t.Context(), collection, list.Objects[0].Key)
	if err != nil || details.State != kube.Responded || details.Object.Status != "Metadata only" ||
		strings.Contains(fmt.Sprint(details), "hide-this") || seen.Load() != 3 {
		t.Fatalf("custom detail %+v %v, request count %d", details, err, seen.Load())
	}
}

func TestConfiguredCustomDiscoveryWhenDefinitionsAreForbidden(t *testing.T) {
	key := resource.CustomKey{Group: "fleet.example.test", Version: "v1", Plural: "widgets", Namespaced: true}
	var seen atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen.Add(1)
		switch r.URL.Path {
		case "/apis/apiextensions.k8s.io/v1/customresourcedefinitions":
			w.WriteHeader(403)
		case "/apis/fleet.example.test/v1":
			fmt.Fprint(w, `{"kind":"APIResourceList","apiVersion":"v1","groupVersion":"fleet.example.test/v1","resources":[{"name":"widgets","namespaced":true,"kind":"Widget","verbs":["get","list"]},{"name":"other","namespaced":true,"kind":"Other","verbs":["get","list"]}]}`)
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(server.Close)
	path := withSource(t, t.TempDir(), "target.yaml", server.URL, serverCA(server), "    token: fixture")
	c, err := app.New(fleet.Inputs{Files: []string{path}, Custom: []resource.CustomKey{key}}).Discover(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	out, err := openSession(t, c, c.Search("")[0]).Inventory(t.Context(), resource.Collection{Kind: resource.Definitions}, resource.Scope{})
	if err != nil || len(out.Objects) != 1 || out.State != kube.Forbidden || seen.Load() != 2 {
		t.Fatalf("unexpected discovery fallback %+v %v, request count %d", out, err, seen.Load())
	}
	if spec := out.Objects[0].Customs[0]; spec.Key != key || !spec.Allowed {
		t.Fatalf("unexpected projected discovery type %+v", spec)
	}
}

func TestMetricsReadsUseSelectedScopeAndPreserveSource(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	birth := now.Add(-time.Minute).Format(time.RFC3339)
	stamp := now.Format(time.RFC3339)
	var lock sync.Mutex
	var requests []string
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lock.Lock()
		requests = append(requests, r.Method+" "+r.URL.RequestURI())
		lock.Unlock()
		if r.Header.Get("Authorization") != "Bearer fixture" {
			w.WriteHeader(401)
			return
		}
		switch r.URL.RequestURI() {
		case "/api/v1/namespaces/ops/pods?limit=250", "/api/v1/namespaces/ops/pods/worker":
			pod := fmt.Sprintf(`{"metadata":{"name":"worker","uid":"p1","namespace":"ops","creationTimestamp":%q},"spec":{"containers":[{"name":"app","resources":{"requests":{"cpu":"500m","memory":"512Mi"},"limits":{"cpu":"1","memory":"1Gi"}}}]},"status":{"phase":"Running","containerStatuses":[{"name":"app","ready":true,"state":{"running":{"startedAt":%q}}}]}}`, birth, birth)
			if r.URL.RawQuery != "" {
				fmt.Fprintf(w, `{"kind":"PodList","apiVersion":"v1","items":[%s]}`, pod)
			} else {
				fmt.Fprint(w, strings.Replace(pod, "{", `{"kind":"Pod","apiVersion":"v1",`, 1))
			}
		case "/apis/metrics.k8s.io/v1beta1/namespaces/ops/pods?limit=250":
			fmt.Fprintf(w, `{"kind":"PodMetricsList","apiVersion":"metrics.k8s.io/v1beta1","items":[{"metadata":{"name":"worker","namespace":"ops"},"timestamp":%q,"window":"15s","containers":[{"name":"app","usage":{"cpu":"980m","memory":"950Mi"}}]}]}`, stamp)
		case "/apis/metrics.k8s.io/v1beta1/namespaces/ops/pods/worker":
			fmt.Fprintf(w, `{"kind":"PodMetrics","apiVersion":"metrics.k8s.io/v1beta1","metadata":{"name":"worker","namespace":"ops"},"timestamp":%q,"window":"15s","containers":[{"name":"app","usage":{"cpu":"980m","memory":"950Mi"}}]}`, stamp)
		case "/api/v1/pods?limit=250":
			w.WriteHeader(403)
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(server.Close)
	path := withSource(t, t.TempDir(), "target.yaml", server.URL, serverCA(server), "    token: fixture")
	c := discover(t, path)
	if len(requests) != 0 {
		t.Fatal("discovery sent an API request")
	}
	session := openSession(t, c, c.Search("")[0])
	ns := resource.Scope{Namespace: "ops"}
	pods := resource.Collection{Kind: resource.Pods}
	list, err := session.InventoryWithMetrics(t.Context(), pods, ns)
	if err != nil || list.State != kube.Responded || len(list.Objects) != 1 || len(list.PodMetrics.Pods) != 1 {
		t.Fatalf("pod inventory/matched metrics %+v %v", list, err)
	}
	r := metrics.Pod(list.Objects[0], list.PodMetrics, now)
	if r.CPU.ByRequest.Percent() != "196%" {
		t.Fatalf("pod ratio %+v", r.CPU)
	}
	details, err := session.ObjectWithMetrics(t.Context(), pods, list.Objects[0].Key)
	if err != nil || details.State != kube.Responded || len(details.PodMetrics.Pods) != 1 ||
		metrics.Pod(details.Object, details.PodMetrics, now).Memory.ByLimit.Percent() != "93%" {
		t.Fatalf("pod detail did not decode its matched sample: %+v %v", details, err)
	}
	denied, err := session.InventoryWithMetrics(t.Context(), pods, resource.Scope{})
	if err != nil || denied.State != kube.Forbidden || denied.PodMetrics.State != "" {
		t.Fatalf("denied inventory also tried metrics: %+v %v", denied, err)
	}
	lock.Lock()
	defer lock.Unlock()
	if len(requests) != 5 {
		t.Fatalf("unexpected request envelope %v", requests)
	}
}

func TestMetricsAccessStatesAreIndependentOfInventory(t *testing.T) {
	stamp := time.Now().UTC().Format(time.RFC3339)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case !strings.Contains(r.URL.Path, "metrics.k8s.io"):
			fmt.Fprint(w, `{"kind":"PodList","apiVersion":"v1","items":[{"metadata":{"name":"worker","uid":"p1","namespace":"ops"}}]}`)
		case strings.HasPrefix(r.URL.Path, "/missing/"):
			w.WriteHeader(404)
		case strings.HasPrefix(r.URL.Path, "/forbidden/"):
			w.WriteHeader(403)
		case strings.HasPrefix(r.URL.Path, "/unavailable/"):
			w.WriteHeader(503)
		case r.URL.Query().Get("continue") != "":
			w.WriteHeader(429)
		default:
			fmt.Fprintf(w, `{"kind":"PodMetricsList","apiVersion":"metrics.k8s.io/v1beta1","metadata":{"continue":"next"},"items":[{"metadata":{"name":"worker","namespace":"ops"},"timestamp":%q,"window":"15s","containers":[]}]}`, stamp)
		}
	}))
	t.Cleanup(server.Close)
	dir := t.TempDir()
	for _, name := range []string{"missing", "forbidden", "unavailable", "partial"} {
		t.Run(name, func(t *testing.T) {
			p := withSource(t, dir, name+".yaml", server.URL+"/"+name, serverCA(server), "    token: fixture")
			c := discover(t, p)
			out, err := openSession(t, c, c.Search("")[0]).InventoryWithMetrics(t.Context(),
				resource.Collection{Kind: resource.Pods}, resource.Scope{Namespace: "ops"})
			if err != nil || len(out.Objects) != 1 || out.State != kube.Responded {
				t.Fatalf("metrics error hid inventory: %+v %v", out, err)
			}
			want := map[string]kube.State{"missing": kube.Missing, "forbidden": kube.Forbidden, "unavailable": kube.Unavailable, "partial": kube.Throttled}[name]
			if out.PodMetrics.State != string(want) || out.PodMetrics.Partial != (name == "partial") {
				t.Fatalf("wrong metrics state: %+v", out.PodMetrics)
			}
		})
	}
}

func TestFleetHealthHonorsClusterDeploymentRBAC(t *testing.T) {
	for _, tc := range []struct {
		name                  string
		probeCode, deployCode int
		health                app.Health
		coverage              app.Coverage
	}{
		{"probe forbidden but inventory allowed", 403, 200, app.Healthy, app.CoverageComplete},
		{"deployment list forbidden", 200, 403, app.Unknown, app.CoveragePartial},
		{"deployment API unavailable", 200, 503, app.Unknown, app.CoveragePartial},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var scoped atomic.Int32
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet {
					t.Errorf("unexpected method %s", r.Method)
					w.WriteHeader(405)
					return
				}
				switch r.URL.Path {
				case "/version":
					w.WriteHeader(tc.probeCode)
					if tc.probeCode == 200 {
						writeVersion(w)
					}
				case "/api/v1/nodes":
					fmt.Fprint(w, `{"kind":"NodeList","apiVersion":"v1","items":[{"metadata":{"uid":"n1"},"status":{"conditions":[{"type":"Ready","status":"True"}]}}]}`)
				case "/apis/apps/v1/deployments":
					w.WriteHeader(tc.deployCode)
					if tc.deployCode == 200 {
						fmt.Fprint(w, `{"kind":"DeploymentList","apiVersion":"apps/v1","items":[]}`)
					}
				case "/apis/apps/v1/namespaces/ops/deployments":
					scoped.Add(1)
					fmt.Fprint(w, `{"kind":"DeploymentList","apiVersion":"apps/v1","items":[]}`)
				default:
					t.Errorf("unexpected route %s", r.URL)
					w.WriteHeader(404)
				}
			}))
			t.Cleanup(server.Close)
			path := withSource(t, t.TempDir(), "target.yaml", server.URL, serverCA(server), "    token: fixture")
			c := discover(t, path)
			session := openSession(t, c, c.Search("")[0])
			sum, err := session.Summary(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			now := time.Now()
			snapshot := app.Snapshot{Observed: now, Summary: sum}
			if snapshot.Health(now) != tc.health || snapshot.Coverage(now) != tc.coverage || scoped.Load() != 0 {
				t.Fatalf("unexpected health %s or coverage %s from %+v; scoped requests %d",
					snapshot.Health(now), snapshot.Coverage(now), sum, scoped.Load())
			}
			if tc.probeCode == 403 && sum.Connection.State != kube.Forbidden {
				t.Fatalf("version denial was hidden: %+v", sum.Connection)
			}
		})
	}
}
