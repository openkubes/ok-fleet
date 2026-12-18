package kube

import (
	"context"
	"net/url"
	"strings"

	"github.com/openkubes/ok-fleet/internal/metrics"
	"github.com/openkubes/ok-fleet/internal/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
)

const metricsVersion = "metrics.k8s.io/v1beta1"
const metricsRoot = "/apis/" + metricsVersion

type podUsage struct {
	Metadata   metricMeta      `json:"metadata"`
	Timestamp  metav1.Time     `json:"timestamp"`
	Window     metav1.Duration `json:"window"`
	Containers []struct {
		Name  string
		Usage resource.Amounts
	}
}

type nodeUsage struct {
	Metadata  metricMeta
	Timestamp metav1.Time
	Window    metav1.Duration
	Usage     resource.Amounts
}

type metricMeta struct {
	Name, Namespace string
}

type NodeFeed struct {
	State   State
	Partial bool
	Samples map[string]metrics.Sample
}

func (c *Client) nodeFeed(ctx context.Context) NodeFeed {
	f := NodeFeed{Samples: make(map[string]metrics.Sample)}
	f.State, f.Partial = metricPages(ctx, c, c.endpoint.Path+metricsRoot+"/nodes", "NodeMetricsList",
		func(n nodeUsage) bool {
			if len(validation.IsDNS1123Subdomain(n.Metadata.Name)) != 0 || n.Metadata.Namespace != "" {
				return false
			}
			if _, duplicate := f.Samples[n.Metadata.Name]; duplicate {
				return false
			}
			f.Samples[n.Metadata.Name] = metrics.Sample{At: n.Timestamp.Time, Window: n.Window.Duration, Usage: n.Usage}
			return true
		})
	return f
}

func podSample(p podUsage) (metrics.PodSample, bool) {
	out := metrics.PodSample{At: p.Timestamp.Time, Window: p.Window.Duration, Containers: make(map[string]resource.Amounts)}
	for _, container := range p.Containers {
		if _, exists := out.Containers[container.Name]; exists || len(validation.IsDNS1123Label(container.Name)) != 0 {
			return metrics.PodSample{}, false
		}
		out.Containers[container.Name] = container.Usage
	}
	return out, true
}

func (c *Client) podFeed(ctx context.Context, scope resource.Scope) metrics.Feed {
	f := metrics.Feed{Pods: make(map[metrics.Name]metrics.PodSample)}
	path := c.endpoint.Path + metricsRoot
	if ns := scope.Namespace; ns != "" {
		if len(validation.IsDNS1123Label(ns)) != 0 {
			return f
		}
		path += "/namespaces/" + ns
	}
	state, partial := metricPages(ctx, c, path+"/pods", "PodMetricsList",
		func(p podUsage) bool {
			if len(validation.IsDNS1123Subdomain(p.Metadata.Name)) != 0 || len(validation.IsDNS1123Label(p.Metadata.Namespace)) != 0 ||
				scope.Namespace != "" && p.Metadata.Namespace != scope.Namespace {
				return false
			}
			key := metrics.Name{Namespace: p.Metadata.Namespace, Name: p.Metadata.Name}
			if _, duplicate := f.Pods[key]; duplicate {
				return false
			}
			m, ok := podSample(p)
			if ok {
				f.Pods[key] = m
			}
			return ok
		})
	f.State, f.Partial = string(state), partial
	return f
}

func (c *Client) podUsage(ctx context.Context, key resource.Key) metrics.Feed {
	f := metrics.Feed{Pods: make(map[metrics.Name]metrics.PodSample)}
	if len(validation.IsDNS1123Label(key.Namespace)) != 0 || len(validation.IsDNS1123Subdomain(key.Name)) != 0 {
		return f
	}
	path := c.endpoint.Path + metricsRoot + "/namespaces/" + key.Namespace + "/pods/" + key.Name
	var response struct {
		podUsage
		Kind, APIVersion string
	}
	state := c.get(ctx, path, "", maxPageBytes, &response)
	f.State = string(state)
	if state != Responded {
		return f
	}
	if response.Kind != "PodMetrics" || response.APIVersion != metricsVersion ||
		response.Metadata.Namespace != key.Namespace || response.Metadata.Name != key.Name {
		f.State = string(Unexpected)
	} else if m, ok := podSample(response.podUsage); ok {
		f.Pods[metrics.Name{Namespace: key.Namespace, Name: key.Name}] = m
	} else {
		f.State = string(Unexpected)
	}
	return f
}

func metricPages[T any](ctx context.Context, c *Client, path, kind string, keep func(T) bool) (State, bool) {
	q := url.Values{"limit": {pageLimit}}
	seen := make(map[string]bool)
	for pageIndex := range maxPages {
		var p page[T]
		state := c.get(ctx, path, q.Encode(), maxPageBytes, &p)
		if state != Responded {
			return state, pageIndex != 0
		}
		if p.Kind != kind || p.APIVersion != metricsVersion || p.Items == nil || len(p.Items) > maxPageObjects {
			return Unexpected, pageIndex != 0
		}
		for _, raw := range p.Items {
			if !keep(raw) {
				return Unexpected, true
			}
		}
		if p.Metadata.Continue == "" {
			return Responded, false
		}
		if !validContinuation(p.Metadata.Continue) || seen[p.Metadata.Continue] {
			return Unexpected, true
		}
		seen[p.Metadata.Continue] = true
		q.Set("continue", p.Metadata.Continue)
	}
	return Responded, true
}

func (g readPolicy) metricRoute(path, query string) bool {
	rest, found := strings.CutPrefix(path, g.origin.Path+metricsRoot+"/")
	if !found {
		return false
	}
	if rest == "nodes" || rest == "pods" {
		return listQuery(query)
	}
	d := resource.Definition{GroupVersion: metricsVersion, Plural: "pods", Namespaced: true}
	return g.matchesCollection(d, path, query)
}
