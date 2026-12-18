package query

import (
	"testing"
	"time"

	"github.com/openkubes/ok-fleet/internal/metrics"
	"github.com/openkubes/ok-fleet/internal/resource"
)

func TestSortingFilteringAndUnroundedThreshold(t *testing.T) {
	now := time.Unix(2000, 0)
	create := now.Add(-time.Minute)
	var objects []resource.Object
	feed := metrics.Feed{Pods: make(map[metrics.Name]metrics.PodSample)}
	for _, spec := range []struct{ name, used string }{
		{"b", "0.08995"}, {"a", "90m"}, {"c", "100m"}, {"d", ""}, {"e", "0.09000"},
	} {
		p := resource.Object{Key: resource.Key{UID: spec.name, Name: spec.name, Namespace: "ops"},
			Status: "Running", Created: create, Containers: []resource.Container{
				{Name: "app", Role: "App", State: "Running", Started: create,
					Budget: resource.Budget{Request: resource.Amounts{CPU: "90m"}, Limit: resource.Amounts{CPU: "100m"}}},
			}}
		objects = append(objects, p)
		feed.Pods[metrics.Name{Namespace: "ops", Name: spec.name}] = metrics.PodSample{
			At: now, Window: 15 * time.Second, Containers: map[string]resource.Amounts{"app": {CPU: spec.used}},
		}
	}
	rows, expire := Rows(resource.Pods, objects, feed, nil, now, Options{Sort: CPUByLimit, Descending: true})
	ids := func(rows []Row) string {
		out := ""
		for _, row := range rows {
			out += row.Name
		}
		return out
	}
	if ids(rows) != "caebd" || !expire.Equal(now.Add(metrics.Freshness)) || rows[3].Pod.CPU.ByLimit.Percent() != "90%" {
		t.Fatalf("unexpected descending or rounded display: %s", ids(rows))
	}
	rows, _ = Rows(resource.Pods, objects, feed, nil, now, Options{Sort: CPUByLimit})
	if ids(rows) != "baecd" {
		t.Fatalf("missing/identity sort ascending: %s", ids(rows))
	}
	rows, _ = Rows(resource.Pods, objects, feed, nil, now, Options{Quick: CPUNear, Text: "ops running"})
	if ids(rows) != "ace" {
		t.Fatalf("near-limit filter rounded an input: %s", ids(rows))
	}
	rows, _ = Rows(resource.Pods, objects, feed, nil, now, Options{Quick: CPUOver})
	if ids(rows) != "c" {
		t.Fatalf("over-request must be strictly greater than 100%%: %s", ids(rows))
	}
	rows, _ = Rows(resource.Pods, objects, feed, nil, now.Add(metrics.Freshness), Options{Quick: CPUNear})
	if len(rows) != 0 {
		t.Fatal("stale samples matched a current filter")
	}
}
