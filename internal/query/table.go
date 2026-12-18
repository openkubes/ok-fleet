// Package query holds reusable sorting and filtering over safe resource rows.
package query

import (
	"cmp"
	"sort"
	"strings"
	"time"

	"github.com/openkubes/ok-fleet/internal/metrics"
	"github.com/openkubes/ok-fleet/internal/resource"
)

type Column string

const (
	Name       Column = "Name"
	Namespace  Column = "Namespace"
	Status     Column = "Status"
	Ready      Column = "Ready"
	Restarts   Column = "Restarts"
	CPU        Column = "CPU"
	CPURequest Column = "CPU request"
	CPULimit   Column = "CPU limit"
	CPUByReq   Column = "CPU/request"
	CPUByLimit Column = "CPU/limit"
	Memory     Column = "Memory"
	MemRequest Column = "Memory request"
	MemLimit   Column = "Memory limit"
	MemByReq   Column = "Memory/request"
	MemByLimit Column = "Memory/limit"
	NodeCPU    Column = "CPU/allocatable"
	NodeMemory Column = "Memory/allocatable"
)

type Quick string

const (
	None       Quick = ""
	CPUOver    Quick = "CPU over request"
	MemoryOver Quick = "Memory over request"
	CPUNear    Quick = "CPU near limit"
	MemoryNear Quick = "Memory near limit"
	MissingReq Quick = "Missing requests"
	MissingLim Quick = "Missing limits"
	Restarted  Quick = "Restarts"
	Unhealthy  Quick = "Unhealthy"
)

func QuickFilters() []Quick {
	return []Quick{None, CPUOver, MemoryOver, CPUNear, MemoryNear, MissingReq, MissingLim, Restarted, Unhealthy}
}

type Row struct {
	resource.Object
	Pod  metrics.PodReport
	Node metrics.NodeReport
}

type Options struct {
	Text       string
	Quick      Quick
	Sort       Column
	Descending bool
	NearLimit  int64
}

func Columns(kind resource.Kind) []Column {
	base := []Column{Name, Namespace, Status}
	switch kind {
	case resource.Pods:
		return append(base, Ready, Restarts, CPU, CPURequest, CPULimit, CPUByReq, CPUByLimit,
			Memory, MemRequest, MemLimit, MemByReq, MemByLimit)
	case resource.Nodes:
		return append(base, NodeCPU, NodeMemory)
	default:
		return base
	}
}

func Rows(kind resource.Kind, objects []resource.Object, pods metrics.Feed, nodes map[string]metrics.Sample, now time.Time, options Options) ([]Row, time.Time) {
	rows := make([]Row, 0, len(objects))
	var expire time.Time
	text := strings.Fields(strings.ToLower(options.Text))
	for _, object := range objects {
		row := Row{Object: object}
		var stamp time.Time
		switch kind {
		case resource.Pods:
			row.Pod = metrics.Pod(object, pods, now)
			stamp = row.Pod.SampleAt
		case resource.Nodes:
			sample := nodes[object.Name]
			row.Node.Add(object, sample, now)
			stamp = sample.At
		}
		if !stamp.IsZero() {
			staleAt := stamp.Add(metrics.Freshness)
			if staleAt.After(now) && (expire.IsZero() || staleAt.Before(expire)) {
				expire = staleAt
			}
			validAt := stamp.Add(-5 * time.Second)
			if validAt.After(now) && (expire.IsZero() || validAt.Before(expire)) {
				expire = validAt
			}
		}
		if textMatch(row, text) && quickMatch(row, options) {
			rows = append(rows, row)
		}
	}
	sort.SliceStable(rows, func(i, j int) bool { return compare(rows[i], rows[j], options) < 0 })
	return rows, expire
}

func textMatch(row Row, terms []string) bool {
	text := strings.ToLower(row.Name + " " + row.Namespace + " " + row.Status)
	for _, term := range terms {
		if !strings.Contains(text, term) {
			return false
		}
	}
	return true
}

func quickMatch(r Row, options Options) bool {
	n := options.NearLimit
	if n <= 0 {
		n = 90
	}
	switch options.Quick {
	case CPUOver:
		return r.Pod.CPU.ByRequest.Exceeds(100)
	case MemoryOver:
		return r.Pod.Memory.ByRequest.Exceeds(100)
	case CPUNear:
		return r.Pod.CPU.ByLimit.AtLeast(n)
	case MemoryNear:
		return r.Pod.Memory.ByLimit.AtLeast(n)
	case MissingReq:
		return metrics.MissingBudget(r.Object, false)
	case MissingLim:
		return metrics.MissingBudget(r.Object, true)
	case Restarted:
		return r.Restarts > 0
	case Unhealthy:
		return r.Unhealthy
	default:
		return true
	}
}

func (r Row) Number(c Column) metrics.Value {
	switch c {
	case CPU:
		return r.Pod.CPU.Usage
	case CPURequest:
		return r.Pod.CPU.Request
	case CPULimit:
		return r.Pod.CPU.Limit
	case CPUByReq:
		return r.Pod.CPU.ByRequest
	case CPUByLimit:
		return r.Pod.CPU.ByLimit
	case Memory:
		return r.Pod.Memory.Usage
	case MemRequest:
		return r.Pod.Memory.Request
	case MemLimit:
		return r.Pod.Memory.Limit
	case MemByReq:
		return r.Pod.Memory.ByRequest
	case MemByLimit:
		return r.Pod.Memory.ByLimit
	case NodeCPU:
		return r.Node.CPU.Percent()
	case NodeMemory:
		return r.Node.Memory.Percent()
	default:
		return metrics.Value{}
	}
}

func compare(a, b Row, opts Options) int {
	var order int
	switch opts.Sort {
	case Namespace:
		order = strings.Compare(a.Namespace, b.Namespace)
	case Status:
		order = strings.Compare(a.Status, b.Status)
	case Restarts:
		order = cmp.Compare(a.Restarts, b.Restarts)
	case Ready:
		order = cmp.Compare(ready(a), ready(b))
	case Name, "":
		order = strings.Compare(a.Name, b.Name)
	default:
		u, v := a.Number(opts.Sort), b.Number(opts.Sort)
		if u.Current() != v.Current() {
			if u.Current() {
				return -1
			}
			return 1
		}
		if u.Current() {
			order = u.Compare(v)
		}
	}
	if opts.Descending {
		order = -order
	}
	if order != 0 {
		return order
	}
	return cmp.Or(strings.Compare(a.Namespace, b.Namespace), strings.Compare(a.Name, b.Name), strings.Compare(a.UID, b.UID))
}

func ready(r Row) int {
	n := 0
	for _, c := range r.Containers {
		if c.Ready && (c.Role == "App" || c.Role == "Sidecar") {
			n++
		}
	}
	return n
}
