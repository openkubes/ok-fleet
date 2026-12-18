package metrics

import (
	"testing"
	"time"

	"github.com/openkubes/ok-fleet/internal/resource"
)

func TestPodRatiosAndCohortCoverage(t *testing.T) {
	now := time.Unix(1000, 0)
	birth := now.Add(-time.Minute)
	p := resource.Object{Key: resource.Key{Name: "worker", Namespace: "ops"}, Created: birth, Containers: []resource.Container{
		{Name: "app", Role: "App", State: "Running", Started: birth, Budget: resource.Budget{
			Request: resource.Amounts{CPU: "500m", Memory: "512Mi"}, Limit: resource.Amounts{CPU: "1", Memory: "1Gi"},
		}},
		{Name: "init", Role: "Init", State: "Terminated", Started: birth, Budget: resource.Budget{
			Request: resource.Amounts{CPU: "8"}, Limit: resource.Amounts{CPU: "8"},
		}},
		{Name: "debug", Role: "Ephemeral", State: "Running", Started: birth},
	}}
	p.Budget = resource.Budget{Request: resource.Amounts{CPU: "4", Memory: "8Gi"}, Limit: resource.Amounts{CPU: "8", Memory: "16Gi"}}
	p.Overhead = resource.Amounts{CPU: "25m", Memory: "32Mi"}
	sample := PodSample{At: now, Window: 15 * time.Second, Containers: map[string]resource.Amounts{
		"app":  {CPU: "980m", Memory: "950Mi"},
		"init": {CPU: "4"}, "debug": {CPU: "5m"},
	}}
	f := Feed{Pods: map[Name]PodSample{{"ops", "worker"}: sample}}
	r := Pod(p, f, now)
	if r.Expected != 1 || r.ObservedCPU != 1 || r.CPU.ByRequest.Percent() != "196%" ||
		r.CPU.ByLimit.Percent() != "98%" || r.Memory.ByRequest.Percent() != "186%" ||
		r.Memory.ByLimit.Percent() != "93%" || r.Memory.ByRequest.Number.FloatString(6) != "185.546875" ||
		r.Containers["debug"].CPU.ByRequest.State != Unset {
		t.Fatalf("unexpected normalized report: %+v", r)
	}
	stale := Pod(p, f, now.Add(Freshness))
	if stale.CPU.ByRequest.Current() || stale.CPU.ByRequest.Percent() != "~196%" {
		t.Fatalf("expected marked stale ratio: %+v", stale.CPU)
	}
	p.Containers = append(p.Containers, resource.Container{
		Name: "sidecar", Role: "Sidecar", State: "Running", Started: birth,
		Budget: resource.Budget{Request: resource.Amounts{CPU: "500m", Memory: "128Mi"}},
	})
	incomplete := Pod(p, f, now)
	if incomplete.Expected != 2 || incomplete.ObservedCPU != 1 || incomplete.CPU.ByRequest.State != Partial ||
		incomplete.Containers["app"].CPU.ByRequest.Percent() != "196%" {
		t.Fatalf("missing sidecar coerced coverage: %+v", incomplete)
	}
	sample.Containers["sidecar"] = resource.Amounts{CPU: "20m", Memory: "50Mi"}
	complete := Pod(p, f, now)
	if complete.CPU.ByRequest.Percent() != "100%" || complete.CPU.ByLimit.State != Unset ||
		!MissingBudget(p, true) || MissingBudget(p, false) {
		t.Fatalf("ratios must use sums and complete denominators: %+v", complete)
	}
}

func TestMetricTimeAndZeroSemantics(t *testing.T) {
	now := time.Unix(1000, 0)
	s := Sample{At: now, Window: 15 * time.Second, Usage: resource.Amounts{CPU: "0", Memory: "64Mi"}}
	cpu, mem := usage(s, now.Add(-5*time.Second), now)
	if cpu.State != Missing || mem.Memory() != "64Mi" {
		t.Fatal("a CPU window overlapping recreation must not suppress a valid memory point")
	}
	cpu, _ = usage(s, now.Add(-time.Minute), now)
	if cpu.CPU() != "0m" || Ratio(cpu, Quantity("0", Unset)).State != Unset ||
		Ratio(cpu, Quantity("100m", Unset)).Percent() != "0%" {
		t.Fatal("zero usage and zero denominator must stay distinct")
	}
	s.At = now.Add(6 * time.Second)
	cpu, _ = usage(s, now.Add(-time.Minute), now)
	if cpu.State != Missing || Quantity("1e2147483640", Missing).Current() || Quantity("-1m", Missing).Current() {
		t.Fatal("future or invalid numeric samples were accepted")
	}
}

func TestWeightedNodeAndFleetCoverage(t *testing.T) {
	now := time.Unix(1000, 0)
	makeNode := func(cpu, alloc string) NodeReport {
		var report NodeReport
		report.Add(resource.Object{Created: now.Add(-time.Minute), Allocatable: resource.Amounts{CPU: alloc, Memory: "8Gi"}},
			Sample{At: now, Window: time.Second, Usage: resource.Amounts{CPU: cpu, Memory: "1Gi"}}, now)
		report.Complete = true
		return report
	}
	a, b := makeNode("500m", "2"), makeNode("4", "8")
	r := NodeReport{Complete: true}
	r.Combine(a, now)
	r.Combine(b, now)
	if r.CPU.Percent().Percent() != "45%" || r.CPU.Observed != 2 || r.Expected != 2 || !r.Complete {
		t.Fatalf("unexpected weighted ratio %+v", r)
	}
	b.observations[0].sample.At = now.Add(-Freshness)
	b.Oldest = b.observations[0].sample.At
	r = NodeReport{Complete: true}
	r.Combine(a, now)
	r.Combine(b, now)
	if r.CPU.Percent().Percent() != "25%" || r.CPU.Observed != 1 || r.Expected != 2 || r.Complete {
		t.Fatalf("stale usage or denominator contributed: %+v", r)
	}
}

func TestNodeCoverageExpiresIndependently(t *testing.T) {
	then := time.Unix(1000, 0)
	node := resource.Object{Created: then.Add(-time.Minute), Allocatable: resource.Amounts{CPU: "2", Memory: "8Gi"}}
	var report NodeReport
	report.Add(node, Sample{At: then, Window: time.Second, Usage: resource.Amounts{CPU: "500m", Memory: "1Gi"}}, then)
	report.Add(node, Sample{At: then.Add(20 * time.Second), Window: time.Second, Usage: resource.Amounts{CPU: "1", Memory: "4Gi"}}, then.Add(20*time.Second))
	report.Complete = true
	fresh := report.Current(then.Add(Freshness))
	if fresh.CPU.Observed != 1 || fresh.Expected != 2 || fresh.Complete || fresh.CPU.Percent().Percent() != "50%" {
		t.Fatalf("fresh observed node was lost when a peer expired: %+v", fresh)
	}
}
