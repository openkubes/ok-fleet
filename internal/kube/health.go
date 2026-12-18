package kube

import (
	"context"
	"net/url"
	"time"

	"github.com/openkubes/ok-fleet/internal/metrics"
	"github.com/openkubes/ok-fleet/internal/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	maxPageBytes   = 2 << 20
	maxPages       = 4
	maxPageObjects = 250
	summaryTimeout = 12 * time.Second
)

// Evidence records the observed inventory only. Total is never a claim about
// unread pages. ScaledToZero contributes coverage but no availability signal.
type Evidence struct {
	Read                      State
	Total, Good, Bad, Unknown int
	ScaledToZero              int
	Truncated                 bool
}

func (e Evidence) Complete() bool {
	return e.Read == Responded && !e.Truncated && e.Unknown == 0
}

type Summary struct {
	Connection         Result
	Nodes, Deployments Evidence
	Utilization        metrics.NodeReport
}

func (c *Client) Summary(ctx context.Context) Summary {
	return c.summary(ctx, false)
}

func (c *Client) FleetSummary(ctx context.Context) Summary {
	return c.summary(ctx, true)
}

func (c *Client) summary(ctx context.Context, withMetrics bool) Summary {
	ctx, cancel := context.WithTimeout(ctx, summaryTimeout)
	defer cancel()
	out := Summary{Connection: c.Probe(ctx)}
	if out.Connection.State != Responded {
		return out
	}
	var observed []node
	out.Nodes = listEvidence(ctx, c, c.routes.nodes, "NodeList", "v1", func(n node) (string, signal) {
		if withMetrics {
			observed = append(observed, n)
		}
		return nodeSignal(n)
	})
	out.Deployments = listEvidence(ctx, c, c.routes.deployments, "DeploymentList", "apps/v1",
		func(d deployment) (string, signal) { return deploymentSignal(d, c.namespace) })
	if !withMetrics {
		return out
	}
	f := c.nodeFeed(ctx)
	out.Utilization.FeedState = string(f.State)
	out.Utilization.Complete = out.Nodes.Read == Responded && !out.Nodes.Truncated && f.State == Responded && !f.Partial
	now := time.Now()
	seen := make(map[string]bool)
	for _, n := range observed {
		if n.Metadata.Name == "" || seen[n.Metadata.Name] {
			out.Utilization.Expected++
			out.Utilization.Complete = false
			continue
		}
		seen[n.Metadata.Name] = true
		out.Utilization.Add(resource.Object{
			Created:     n.Metadata.CreationTimestamp.Time,
			Allocatable: n.Status.Allocatable,
		}, f.Samples[n.Metadata.Name], now)
	}
	u := &out.Utilization
	u.Complete = u.Complete && u.Expected > 0 && u.CPU.Observed == u.Expected && u.Memory.Observed == u.Expected
	return out
}

type page[T any] struct {
	APIVersion string `json:"apiVersion"`
	Kind       string `json:"kind"`
	Metadata   struct {
		Continue string `json:"continue"`
	} `json:"metadata"`
	Items []T `json:"items"`
}

type signal uint8

const (
	unknown signal = iota
	good
	bad
	zero
)

func listEvidence[T any](ctx context.Context, c *Client, route, kind, version string, classify func(T) (string, signal)) Evidence {
	q := url.Values{"limit": {pageLimit}}
	seen := make(map[string]bool)
	tokens := make(map[string]bool, maxPages)
	var out Evidence
	for range maxPages {
		var p page[T]
		out.Read = c.get(ctx, route, q.Encode(), maxPageBytes, &p)
		if out.Read != Responded {
			return out
		}
		if p.Kind != kind || p.APIVersion != version || p.Items == nil || len(p.Items) > maxPageObjects {
			out.Read = Unexpected
			return out
		}
		for _, item := range p.Items {
			id, state := classify(item)
			out.Total++
			if id == "" || seen[id] {
				state = unknown
			}
			seen[id] = true
			switch state {
			case good:
				out.Good++
			case bad:
				out.Bad++
			case zero:
				out.ScaledToZero++
			default:
				out.Unknown++
			}
		}
		token := p.Metadata.Continue
		if token == "" {
			return out
		}
		if !validContinuation(token) || tokens[token] {
			out.Read = Unexpected
			return out
		}
		tokens[token] = true
		q.Set("continue", token)
	}
	out.Truncated = true
	return out
}

type node struct {
	Metadata struct {
		UID, Name         string
		CreationTimestamp metav1.Time
	} `json:"metadata"`
	Status struct {
		Allocatable resource.Amounts
		Conditions  []struct {
			Type, Status string
		} `json:"conditions"`
	} `json:"status"`
}

func nodeSignal(n node) (string, signal) {
	found := false
	state := unknown
	for _, c := range n.Status.Conditions {
		if c.Type != "Ready" {
			continue
		}
		if found {
			return n.Metadata.UID, unknown
		}
		found = true
		switch c.Status {
		case "True":
			state = good
		case "False":
			state = bad
		}
	}
	return n.Metadata.UID, state
}

type deployment struct {
	Metadata struct {
		UID, Namespace string
		Generation     int64
	} `json:"metadata"`
	Spec struct {
		Replicas *int32 `json:"replicas"`
	} `json:"spec"`
	Status struct {
		ObservedGeneration int64
		AvailableReplicas  int32
	} `json:"status"`
}

func deploymentSignal(d deployment, namespace string) (string, signal) {
	uid := d.Metadata.UID
	desired := int32(1)
	if d.Spec.Replicas != nil {
		desired = *d.Spec.Replicas
	}
	switch {
	case d.Metadata.Namespace != namespace || desired < 0:
		return uid, unknown
	case desired == 0:
		return uid, zero
	case d.Metadata.Generation <= 0 || d.Status.ObservedGeneration < d.Metadata.Generation ||
		d.Status.AvailableReplicas < 0:
		return uid, unknown
	case d.Status.AvailableReplicas < desired:
		return uid, bad
	default:
		return uid, good
	}
}
