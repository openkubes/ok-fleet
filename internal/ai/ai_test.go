package ai

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/openkubes/ok-fleet/internal/diagnose"
)

func report() diagnose.Report {
	node := diagnose.Ref{Kind: "Node", Cluster: "prod-eu", Name: "worker-secret-7", Context: "admin@prod-eu", Source: "/Users/op/.kube/prod.yaml"}
	vm := diagnose.Ref{Kind: "VirtualMachine", Cluster: "infra", Namespace: "tenant-acme", Name: "worker-secret-7", Context: "infra-admin", Source: "/Users/op/.kube/infra.yaml"}
	return diagnose.Report{
		Findings: []diagnose.Finding{{
			ID: "F1", Rule: "node-not-ready", Severity: diagnose.Critical, Subject: node,
			Summary: "Node worker-secret-7 is not Ready; it runs as VM tenant-acme/worker-secret-7 on infra (Stopped)",
			Facts: []diagnose.Fact{{ID: "E1", Subject: node, Key: "Ready", Value: "false", Source: "node status"},
				{ID: "E2", Subject: vm, Key: "VM status", Value: "Stopped", Source: "KubeVirt (host cluster)"}},
			Related: []diagnose.Ref{vm},
			Next:    []string{"kubectl --kubeconfig /Users/op/.kube/prod.yaml --context admin@prod-eu describe node worker-secret-7"},
		}, {
			ID: "F2", Rule: "host-pressure", Severity: diagnose.Warning, Subject: diagnose.Ref{Kind: "Node", Cluster: "infra", Name: "gpu-host"},
			Facts: []diagnose.Fact{{ID: "E3", Subject: diagnose.Ref{Kind: "Node", Cluster: "infra", Name: "gpu-host"}, Key: "memory used %", Value: "95", Source: "metrics.k8s.io", State: "fresh"}},
		}},
		Coverage: []diagnose.Gap{{Cluster: "prod-eu", Area: "GPU utilization (DCGM)", State: "absent", Note: "no DCGM in gpu-operator"}},
	}
}

func TestFindingsLevelPseudonymizesEveryNameAndDropsLocalDetail(t *testing.T) {
	b, p := Build(report(), nil, Findings)
	js := b.JSON()
	for _, leak := range []string{"prod-eu", "worker-secret-7", "tenant-acme", "infra", "gpu-host", "admin@", "/Users/", ".kube", "kubectl", "gpu-operator", "Summary", "Stopped)"} {
		if strings.Contains(js, leak) {
			t.Fatalf("findings level leaks %q:\n%s", leak, js)
		}
	}
	for _, want := range []string{`"rule": "node-not-ready"`, `"value": "Stopped"`, `"id": "E2"`, "Node cluster-1/node-1", "VirtualMachine cluster-2/namespace-1/virtualmachine-1", `"area": "GPU utilization (DCGM)"`} {
		if !strings.Contains(js, want) {
			t.Fatalf("bundle missing %q:\n%s", want, js)
		}
	}
	if got := p.Reveal("Check node-1 on cluster-1 and virtualmachine-1 [E2]; node-99 unknown."); got != "Check worker-secret-7 on prod-eu and worker-secret-7 [E2]; node-99 unknown." {
		t.Fatalf("reveal = %q", got)
	}
	// The same real name in two kinds gets two pseudonyms; one name per kind gets one.
	if strings.Count(js, "node-1") < 2 {
		t.Fatal("pseudonyms are stable within a bundle")
	}
}

func TestNamesLevelSendsNamesButNeverLocalDetail(t *testing.T) {
	b, _ := Build(report(), []string{"F1"}, Names)
	js := b.JSON()
	if !strings.Contains(js, "worker-secret-7") || !strings.Contains(js, "tenant-acme") || strings.Contains(js, "F2") {
		t.Fatalf("names level, selected finding only:\n%s", js)
	}
	for _, leak := range []string{"admin@", "/Users/", ".kube", "kubectl", "gpu-operator"} {
		if strings.Contains(js, leak) {
			t.Fatalf("names level leaks %q", leak)
		}
	}
}

func TestCitationCheck(t *testing.T) {
	b, _ := Build(report(), nil, Findings)
	if unknown, any := b.Check("Root cause is the stopped VM [E2], see F1 and [E9]."); !any || len(unknown) != 1 || unknown[0] != "E9" {
		t.Fatalf("unknown = %v any = %v", unknown, any)
	}
	if _, any := b.Check("No citations at all."); any {
		t.Fatal("an answer without citations is reported as such")
	}
}

func TestProviderConfigurationIsExplicitAndLoopbackOnlyForOllama(t *testing.T) {
	if p, err := New(Config{}); p != nil || err != nil {
		t.Fatal("no provider by default")
	}
	for _, ep := range []string{"http://10.0.0.5:11434", "http://ollama.ai-services.svc:11434", "http://user:pw@127.0.0.1:11434", "http://127.0.0.1:11434/api", "ftp://127.0.0.1:1"} {
		if _, err := New(Config{Provider: "ollama", Model: "m", Endpoint: ep}); err == nil {
			t.Fatalf("%s must be refused", ep)
		}
	}
	if _, err := New(Config{Provider: "ollama"}); err == nil {
		t.Fatal("ollama needs an explicit model")
	}
	if p, err := New(Config{Provider: "ollama", Model: "qwen3:4b", Endpoint: "http://[::1]:11434"}); err != nil || p.Remote() {
		t.Fatalf("loopback ollama: %v", err)
	}
	t.Setenv("OK2_TEST_EMPTY_KEY", "")
	if _, err := New(Config{Provider: "anthropic", KeyEnv: "OK2_TEST_EMPTY_KEY"}); err == nil || strings.Contains(err.Error(), "sk-") {
		t.Fatalf("missing key: %v", err)
	}
	t.Setenv("OK2_TEST_KEY", "sk-test")
	p, err := New(Config{Provider: "anthropic", KeyEnv: "OK2_TEST_KEY"})
	if err != nil || !p.Remote() || p.Name() != "anthropic claude-opus-5-5" || !strings.Contains(p.Destination(), "api.anthropic.com/v1/messages") {
		t.Fatalf("anthropic: %v %+v", err, p)
	}
	if _, err := New(Config{Provider: "openai"}); err == nil {
		t.Fatal("unknown providers are refused")
	}
}

func TestEgressAllowsOnlyTheConfiguredEndpoint(t *testing.T) {
	c := restrictedClient("127.0.0.1:1", "http", "/api/chat")
	for _, u := range []string{"http://127.0.0.1:1/api/tags", "http://127.0.0.2:1/api/chat", "https://127.0.0.1:1/api/chat"} {
		req, _ := http.NewRequest(http.MethodPost, u, strings.NewReader("{}"))
		if _, err := c.Do(req); err == nil || !strings.Contains(err.Error(), "outside the configured endpoint") {
			t.Fatalf("%s: %v", u, err)
		}
	}
	req, _ := http.NewRequest(http.MethodGet, "http://127.0.0.1:1/api/chat", nil)
	if _, err := c.Do(req); err == nil || !strings.Contains(err.Error(), "outside") {
		t.Fatal("only POST")
	}
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://example.invalid/steal", http.StatusTemporaryRedirect)
	}))
	defer redirect.Close()
	u, _ := url.Parse(redirect.URL)
	rc := restrictedClient(u.Host, "http", "/api/chat")
	req, _ = http.NewRequest(http.MethodPost, redirect.URL+"/api/chat", strings.NewReader("{}"))
	if _, err := rc.Do(req); err == nil || !strings.Contains(err.Error(), "redirect") {
		t.Fatalf("redirects: %v", err)
	}
}

func TestOllamaExplainSendsTheBundle(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&got)
		_, _ = io.WriteString(w, `{"message":{"role":"assistant","content":"node-1 is down because virtualmachine-1 is stopped [E2]."}}`)
	}))
	defer srv.Close()
	p, err := New(Config{Provider: "ollama", Model: "qwen3:4b", Endpoint: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	b, ps := Build(report(), nil, Findings)
	answer, err := p.Explain(context.Background(), b)
	if err != nil || ps.Reveal(answer) != "worker-secret-7 is down because worker-secret-7 is stopped [E2]." {
		t.Fatalf("answer %q %v", answer, err)
	}
	msgs := got["messages"].([]any)
	if got["model"] != "qwen3:4b" || got["stream"] != false || msgs[0].(map[string]any)["content"] != System ||
		msgs[1].(map[string]any)["content"] != b.JSON() {
		t.Fatalf("request = %v", got)
	}
}

func TestAnthropicRequestShapeRefusalAndErrors(t *testing.T) {
	var body map[string]any
	var header http.Header
	reply := `{"id":"msg_1","type":"message","role":"assistant","model":"claude-opus-5-5","stop_reason":"end_turn",
		"content":[{"type":"text","text":"cluster-1: node-1 is NotReady because its VM is Stopped [E1][E2]."}],
		"usage":{"input_tokens":10,"output_tokens":10}}`
	status := http.StatusOK
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header = r.Header
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, reply)
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	hc := &http.Client{Transport: egress{scheme: "https", host: u.Host, path: "/v1/messages", next: srv.Client().Transport}}
	p := newAnthropic("sk-test", DefaultAnthropicModel, srv.URL, hc)
	b, _ := Build(report(), nil, Findings)
	answer, err := p.Explain(context.Background(), b)
	if err != nil || !strings.Contains(answer, "[E1][E2]") {
		t.Fatalf("answer %q %v", answer, err)
	}
	if header.Get("X-Api-Key") != "sk-test" && header.Get("Authorization") != "Bearer sk-test" || body["model"] != "claude-opus-5-5" || body["max_tokens"] != float64(16000) {
		t.Fatalf("auth/model: %v %v", header, body)
	}
	if th := body["thinking"].(map[string]any); th["type"] != "adaptive" {
		t.Fatalf("thinking = %v", th)
	}
	if oc := body["output_config"].(map[string]any); oc["effort"] != "medium" {
		t.Fatalf("effort = %v", oc)
	}
	if _, ok := body["fallbacks"]; ok {
		t.Fatal("no automatic fallback to another model")
	}
	if sys := body["system"].([]any); sys[0].(map[string]any)["text"] != System {
		t.Fatal("system prompt")
	}
	if strings.Contains(header.Get("Anthropic-Beta"), "fallback") {
		t.Fatal("no fallback beta")
	}

	reply = `{"id":"msg_2","type":"message","role":"assistant","model":"claude-opus-5-5","stop_reason":"refusal",
		"stop_details":{"type":"refusal","category":"cyber","explanation":"x"},"content":[],"usage":{"input_tokens":1,"output_tokens":0}}`
	if _, err := p.Explain(context.Background(), b); err == nil || !strings.Contains(err.Error(), "declined") {
		t.Fatalf("refusal: %v", err)
	}
	reply, status = `{"type":"error","error":{"type":"invalid_request_error","message":"bad"}}`, http.StatusBadRequest
	if _, err := p.Explain(context.Background(), b); err == nil || !strings.Contains(err.Error(), "HTTP 400") || strings.Contains(err.Error(), "sk-test") {
		t.Fatalf("http error: %v", err)
	}
}

func TestClusterSubjectsShareTheClusterPseudonymSpace(t *testing.T) {
	a := diagnose.Ref{Kind: "Node", Cluster: "prod-a", Name: "n1"}
	clusterB := diagnose.Ref{Kind: "Cluster", Cluster: "prod-b", Name: "prod-b"}
	r := diagnose.Report{Findings: []diagnose.Finding{
		{ID: "F1", Rule: "node-not-ready", Subject: a, Facts: []diagnose.Fact{{ID: "E1", Subject: a, Key: "Ready", Value: "false"}}},
		{ID: "F2", Rule: "pod-unschedulable", Subject: diagnose.Ref{Kind: "Workload", Cluster: "prod-b", Namespace: "x", Name: "y"},
			Facts: []diagnose.Fact{{ID: "E2", Subject: clusterB, Key: "fully allocated GPU resources", Value: "1"}}},
	}}
	b, p := Build(r, nil, Findings)
	js := b.JSON()
	if !strings.Contains(js, `"subject": "Cluster cluster-2"`) || strings.Contains(js, "prod-") {
		t.Fatalf("bundle:\n%s", js)
	}
	if p.Reveal("cluster-1 cluster-2") != "prod-a prod-b" {
		t.Fatalf("reveal = %q", p.Reveal("cluster-1 cluster-2"))
	}
}

func TestRevealAcceptsUnicodeHyphens(t *testing.T) {
	_, p := Build(report(), nil, Findings)
	if got := p.Reveal("Host\u2011pressure on cluster\u20111/node\u20111 and cluster\u20131"); got != "Host\u2011pressure on prod-eu/worker-secret-7 and prod-eu" {
		t.Fatalf("reveal = %q", got)
	}
}
