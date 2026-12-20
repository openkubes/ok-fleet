package kube

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

const handlerPath = "/api/v1/namespaces/kubevirt/pods/https:virt-handler-6t5js:8443/proxy/metrics"

func TestWatchPolicyKubeVirtReadsAreExactAndOptional(t *testing.T) {
	g := watcherPolicy(t, nil)
	watch := enc(url.Values{"watch": {"true"}, "allowWatchBookmarks": {"true"}, "timeoutSeconds": {"300"}})
	launcher := enc(url.Values{"limit": {"250"}, "labelSelector": {LauncherSelector}})
	for _, c := range []struct{ path, raw string }{
		{"/apis/kubevirt.io/v1/virtualmachines", "limit=250"},
		{"/apis/kubevirt.io/v1/virtualmachines", watch},
		{"/apis/kubevirt.io/v1/virtualmachineinstances", watch},
		{"/apis/kubevirt.io/v1/namespaces/ok-ai/virtualmachineinstances", "limit=250"},
		{"/apis/metrics.k8s.io/v1beta1/pods", launcher},
		{"/apis/metrics.k8s.io/v1beta1/pods", enc(url.Values{"limit": {"250"}, "labelSelector": {LauncherSelector}, "continue": {"abc"}})},
		{handlerPath, ""},
		{"/apis/kubevirt.io/v1/kubevirts", "limit=250"},
		{"/api/v1/namespaces/openshift-cnv/pods/https:virt-handler-x1:8443/proxy/metrics", ""},
	} {
		if !g.allows(c.path, c.raw) {
			t.Errorf("should allow %s?%s", c.path, c.raw)
		}
	}
	for _, c := range []struct{ path, raw string }{
		// no mutation-adjacent or other KubeVirt resources
		{"/apis/kubevirt.io/v1/virtualmachineinstancemigrations", watch},
		{"/apis/kubevirt.io/v1/kubevirts", watch}, // installations: LIST only
		{"/apis/kubevirt.io/v1/namespaces/ok-ai/virtualmachines/vm-1", ""},
		{"/apis/subresources.kubevirt.io/v1/namespaces/ok-ai/virtualmachineinstances/vm-1/guestosinfo", ""},
		{"/apis/subresources.kubevirt.io/v1/namespaces/ok-ai/virtualmachineinstances/vm-1/console", ""},
		// Pod metrics only with the exact launcher selector
		{"/apis/metrics.k8s.io/v1beta1/pods", "limit=250"},
		{"/apis/metrics.k8s.io/v1beta1/pods", enc(url.Values{"limit": {"250"}, "labelSelector": {"app=x"}})},
		{"/apis/metrics.k8s.io/v1beta1/pods", enc(url.Values{"limit": {"250"}, "labelSelector": {LauncherSelector}, "watch": {"true"}})},
		{"/apis/metrics.k8s.io/v1beta1/namespaces/ok-ai/pods", launcher},
		{"/api/v1/pods", launcher}, // no selector on other lists
		// the proxy: only virt-handler Pods, port 8443, path /metrics, no query
		{handlerPath, "x=1"},
		{"/api/v1/namespaces/kubevirt/pods/https:virt-api-abc:8443/proxy/metrics", ""},
		{"/api/v1/namespaces/kubevirt/pods/https:virt-handler-6t5js:8080/proxy/metrics", ""},
		{"/api/v1/namespaces/kubevirt/pods/http:virt-handler-6t5js:8443/proxy/metrics", ""},
		{"/api/v1/namespaces/kubevirt/pods/virt-handler-6t5js/proxy/metrics", ""},
		{"/api/v1/namespaces/kubevirt/pods/https:virt-handler-6t5js:8443/proxy/healthz", ""},
		{"/api/v1/namespaces/kubevirt/pods/https:virt-handler-6t5js:8443/proxy/metrics/x", ""},
		{"/api/v1/namespaces/kubevirt/pods/https:virt-handler-a/b:8443/proxy/metrics", ""},
		{"/api/v1/namespaces/kube-system/services/https:virt-handler-x:8443/proxy/metrics", ""},
		{"/api/v1/namespaces/Kube_Virt/pods/https:virt-handler-x:8443/proxy/metrics", ""},
	} {
		if g.allows(c.path, c.raw) {
			t.Errorf("must deny %s?%s", c.path, c.raw)
		}
	}
	if _, ok := HandlerMetricsPath("kubevirt", "virt-api-1"); ok {
		t.Fatal("HandlerMetricsPath must refuse non-virt-handler Pods")
	}
	if p, ok := HandlerMetricsPath("kubevirt", "virt-handler-6t5js"); !ok || p != handlerPath {
		t.Fatalf("HandlerMetricsPath = %q %v", p, ok)
	}
}

func metricsAPI(t *testing.T, body string, status int, seen *[]string) *httptest.Server {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*seen = append(*seen, r.Method+" "+r.URL.RequestURI()+" accept="+r.Header.Get("Accept"))
		switch {
		case r.URL.Path == "/apis/metrics.k8s.io/v1beta1/pods":
			_ = json.NewEncoder(w).Encode(map[string]any{"metadata": map[string]any{}, "items": []any{
				map[string]any{"metadata": map[string]any{"name": "virt-launcher-a", "namespace": "ns"}},
			}})
		case status != http.StatusOK:
			w.WriteHeader(status)
		default:
			_, _ = w.Write([]byte(body))
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestScrapeReadsHandlerMetricsThroughThePolicy(t *testing.T) {
	var seen []string
	body := "# HELP x\nkubevirt_vmi_vcpu_seconds_total{name=\"a\",namespace=\"ns\",id=\"0\"} 12.5\n"
	wc := newSpikeClient(t, metricsAPI(t, body, http.StatusOK, &seen))
	var lines []string
	st := wc.Scrape(context.Background(), "kubevirt", "virt-handler-6t5js", func(l []byte) error {
		lines = append(lines, string(l))
		return nil
	})
	if st != Responded || len(lines) != 2 {
		t.Fatalf("scrape = %v %q", st, lines)
	}
	if len(seen) != 1 || seen[0] != "GET "+handlerPath+" accept=text/plain" {
		t.Fatalf("request = %q", seen)
	}
	if st := wc.Scrape(context.Background(), "kubevirt", "virt-api-1", func([]byte) error { return nil }); st != Forbidden || len(seen) != 1 {
		t.Fatalf("non-handler Pod must be refused before any request: %v %d", st, len(seen))
	}

	n := 0
	_, _, st = wc.ListLabeled(context.Background(), PodMetrics, LauncherSelector, 2, 10, func(json.RawMessage) error { n++; return nil })
	if st != Responded || n != 1 || !strings.Contains(seen[len(seen)-1], "labelSelector=kubevirt.io%3Dvirt-launcher") {
		t.Fatalf("launcher list = %v %d %q", st, n, seen)
	}
	if _, _, st = wc.ListLabeled(context.Background(), PodMetrics, "app=x", 2, 10, func(json.RawMessage) error { return nil }); st == Responded {
		t.Fatal("a selector outside the allowlist must be refused by the policy")
	}
}

func TestScrapeForbiddenAndOversized(t *testing.T) {
	var seen []string
	wc := newSpikeClient(t, metricsAPI(t, "", http.StatusForbidden, &seen))
	if st := wc.Scrape(context.Background(), "kubevirt", "virt-handler-a", func([]byte) error { return nil }); st != Forbidden {
		t.Fatalf("403 = %v, want Forbidden", st)
	}
	long := strings.Repeat("x", scrapeLine+10) + "\n"
	wc = newSpikeClient(t, metricsAPI(t, long, http.StatusOK, &seen))
	if st := wc.Scrape(context.Background(), "kubevirt", "virt-handler-a", func([]byte) error { return nil }); st != Unexpected {
		t.Fatalf("over-long line = %v, want Unexpected", st)
	}
}

func TestWatchPolicyGPUExportersAreExact(t *testing.T) {
	g := watcherPolicy(t, nil)
	for _, c := range []struct{ path, raw string }{
		{"/apis/nvidia.com/v1/clusterpolicies", "limit=250"},
		{"/api/v1/namespaces/gpu-operator/pods/http:nvidia-dcgm-exporter-x1:9400/proxy/metrics", ""},
		{"/api/v1/namespaces/monitoring/pods/http:dcgm-exporter-abcde:9400/proxy/metrics", ""},
		{"/api/v1/namespaces/hami-system/pods/http:hami-device-plugin-q2:9394/proxy/metrics", ""},
	} {
		if !g.allows(c.path, c.raw) {
			t.Errorf("should allow %s?%s", c.path, c.raw)
		}
	}
	watch := enc(url.Values{"watch": {"true"}})
	for _, c := range []struct{ path, raw string }{
		{"/apis/nvidia.com/v1/clusterpolicies", watch},
		{"/apis/nvidia.com/v1/clusterpolicies/cluster-policy", ""},
		{"/apis/nvidia.com/v1alpha1/nvidiadrivers", "limit=250"},
		{"/api/v1/namespaces/gpu-operator/pods/http:nvidia-dcgm-exporter-x1:9400/proxy/metrics", "x=1"},
		{"/api/v1/namespaces/gpu-operator/pods/https:nvidia-dcgm-exporter-x1:9400/proxy/metrics", ""},
		{"/api/v1/namespaces/gpu-operator/pods/http:nvidia-dcgm-exporter-x1:9394/proxy/metrics", ""}, // port of the other exporter
		{"/api/v1/namespaces/gpu-operator/pods/http:nvidia-dcgm-exporter-x1:9400/proxy/healthz", ""},
		{"/api/v1/namespaces/gpu-operator/pods/http:nvidia-device-plugin-x1:9400/proxy/metrics", ""},
		{"/api/v1/namespaces/gpu-operator/pods/http:hami-device-plugin-x:9400/proxy/metrics", ""},
		{"/api/v1/namespaces/gpu-operator/services/http:nvidia-dcgm-exporter:9400/proxy/metrics", ""},
		{"/api/v1/namespaces/gpu-operator/pods/nvidia-dcgm-exporter-x1/exec", ""},
		{"/api/v1/namespaces/gpu-operator/pods/http:nvidia-dcgm-exporter-x1:9400/proxy/metrics/../../exec", ""},
	} {
		if g.allows(c.path, c.raw) {
			t.Errorf("must deny %s?%s", c.path, c.raw)
		}
	}
	if _, ok := ExporterPath(DCGM, "gpu-operator", "nvidia-device-plugin-1"); ok {
		t.Fatal("ExporterPath must refuse a Pod not named like the exporter")
	}
	if _, ok := ExporterPath(Exporter{Scheme: "http", Port: "22", NamePart: "x"}, "ns", "x-1"); ok {
		t.Fatal("ExporterPath must refuse unknown exporters")
	}
}
