package kube

import (
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"

	"github.com/openkubes/ok-fleet/internal/fleet"
	"github.com/openkubes/ok-fleet/internal/resource"
	corev1 "k8s.io/api/core/v1"
)

func TestSupplementaryReadPolicy(t *testing.T) {
	origin, err := url.Parse("https://unit.invalid/p")
	if err != nil {
		t.Fatal(err)
	}
	policy := readPolicy{origin: *origin, explorer: true}
	for _, tc := range []struct {
		path, query string
		ok          bool
	}{
		{"/p/api/v1/pods", "fieldSelector=spec.nodeName%3Dnode-one&limit=250", true},
		{"/p/api/v1/namespaces/ops/pods", "continue=token&fieldSelector=spec.nodeName%3Dnode-one&limit=250", true},
		{"/p/api/v1/namespaces/ops/pods", "fieldSelector=spec.nodeName%3Dnode-one%2Cmetadata.name%3Dother&limit=250", false},
		{"/p/api/v1/pods", "fieldSelector=spec.nodeName%21%3Dnode-one&limit=250", false},
		{"/p/api/v1/pods", "fieldSelector=spec.nodeName%3Dnode-one&limit=250&watch=true", false},
		{"/p/api/v1/namespaces/ops/pods/worker", "fieldSelector=spec.nodeName%3Dnode-one&limit=250", false},
		{"/p/api/v1/namespaces/ops/services", "fieldSelector=spec.nodeName%3Dnode-one&limit=250", false},
		{"/p/apis/discovery.k8s.io/v1/endpointslices", "limit=250", true},
		{"/p/apis/discovery.k8s.io/v1/namespaces/ops/endpointslices", "continue=token&limit=250", true},
		{"/p/apis/discovery.k8s.io/v1/namespaces/ops/endpointslices/test", "", false},
		{"/p/apis/discovery.k8s.io/v1/endpointslices", "labelSelector=any&limit=250", false},
	} {
		if got := policy.inventoryRoute(tc.path, tc.query); got != tc.ok {
			t.Fatalf("%s?%s allowed = %v; want %v", tc.path, tc.query, got, tc.ok)
		}
	}
}

func TestNodeWorkloadProjectionUsesEffectiveDeclaredBudgets(t *testing.T) {
	pod := corev1.Pod{}
	err := json.Unmarshal([]byte(`{
	  "metadata": {"name": "worker", "namespace": "ops", "uid": "pod-1"},
	  "spec": {
	    "nodeName": "node-one",
	    "overhead": {"cpu":"100m"},
	    "initContainers": [
	      {"name":"mesh", "restartPolicy":"Always", "resources":{"requests":{"cpu":"200m"}, "limits":{"cpu":"400m"}}},
	      {"name":"setup", "resources":{"requests":{"cpu":"1"}, "limits":{"cpu":"2"}}}
	    ],
	    "containers": [{"name":"app", "resources":{"requests":{"cpu":"500m"}, "limits":{"cpu":"1"}}}]
	  },
	  "status":{"phase":"Running"}
	}`), &pod)
	if err != nil {
		t.Fatal(err)
	}
	out := projectedAllocation(pod)
	if out.NodeName != "node-one" || out.Budget.Request.CPU != "1300m" || out.Budget.Limit.CPU != "2500m" {
		t.Fatalf("unexpected workloads projection: %+v", out)
	}
	pod.Status.Phase = corev1.PodSucceeded
	if got := projectedAllocation(pod).Budget; got != (resource.Budget{}) {
		t.Fatalf("terminal Pod contributed a budget: %+v", got)
	}
}

func TestAuxiliaryDenialPreservesServiceAndNodeDetails(t *testing.T) {
	var denied atomic.Int32
	api := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer fixture" {
			t.Error("wrong request method or account")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/namespaces/ops/services/demo":
			fmt.Fprint(w, `{"apiVersion":"v1","kind":"Service","metadata":{"name":"demo","namespace":"ops","uid":"svc"},"spec":{"type":"ClusterIP"}}`)
		case "/api/v1/nodes/worker":
			fmt.Fprint(w, `{"apiVersion":"v1","kind":"Node","metadata":{"name":"worker","uid":"node"},"status":{"allocatable":{"cpu":"2","memory":"8Gi","pods":"100"}}}`)
		case "/apis/metrics.k8s.io/v1beta1/nodes":
			fmt.Fprint(w, `{"apiVersion":"metrics.k8s.io/v1beta1","kind":"NodeMetricsList","items":[]}`)
		case "/apis/discovery.k8s.io/v1/namespaces/ops/endpointslices", "/api/v1/pods":
			denied.Add(1)
			w.WriteHeader(http.StatusForbidden)
		default:
			t.Errorf("unexpected route %s", r.URL)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer api.Close()
	pemCA := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: api.Certificate().Raw})
	client, err := New(fleet.Material{Server: api.URL, Namespace: "ops", CA: pemCA, Token: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	service := client.ObjectWithMetrics(t.Context(), resource.Collection{Kind: resource.Services}, resource.Key{Namespace: "ops", Name: "demo", UID: "svc"})
	if service.State != Responded || service.Object.Endpoints.Available || service.Object.Endpoints.State != string(Forbidden) ||
		service.Object.Field("Type") != "ClusterIP" || service.Object.Status != "" {
		t.Fatalf("endpoint denial affected the Service: %+v", service)
	}
	node := client.ObjectWithMetrics(t.Context(), resource.Collection{Kind: resource.Nodes}, resource.Key{Name: "worker", UID: "node"})
	if node.State != Responded || node.Object.NodeInfo == nil || node.Object.NodeInfo.Workloads.Available ||
		node.Object.NodeInfo.Workloads.State != string(Forbidden) || node.Object.NodeInfo.AllocatablePods != "100" {
		t.Fatalf("pod denial affected the Node: %+v", node)
	}
	if denied.Load() != 2 {
		t.Fatalf("expected two optional reads denied, got %d", denied.Load())
	}
}
