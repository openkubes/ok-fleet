// Package query holds reusable sorting and filtering over safe resource rows.
package query

import (
	"cmp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/openkubes/ok-fleet/internal/metrics"
	"github.com/openkubes/ok-fleet/internal/resource"
)

type Column string

const (
	Name         Column = "Name"
	Namespace    Column = "Namespace"
	Status       Column = "Status"
	Ready        Column = "Ready"
	Restarts     Column = "Restarts"
	CPU          Column = "CPU"
	CPURequest   Column = "CPU request"
	CPULimit     Column = "CPU limit"
	CPUByReq     Column = "CPU/request"
	CPUByLimit   Column = "CPU/limit"
	Memory       Column = "Memory"
	MemRequest   Column = "Memory request"
	MemLimit     Column = "Memory limit"
	MemByReq     Column = "Memory/request"
	MemByLimit   Column = "Memory/limit"
	NodeCPU      Column = "CPU/allocatable"
	NodeMemory   Column = "Memory/allocatable"
	Age          Column = "Age"
	ServiceType  Column = "Type"
	ClusterIP    Column = "Cluster IP"
	External     Column = "External"
	Ports        Column = "Ports"
	Endpoints    Column = "Ready endpoints"
	Roles        Column = "Roles"
	Version      Column = "Version"
	NodeCPUUse   Column = "CPU used/allocatable"
	NodeMemUse   Column = "Memory used/allocatable"
	NodeCPUReq   Column = "Scheduled CPU requests"
	NodeCPULim   Column = "Scheduled CPU limits"
	NodeMemReq   Column = "Scheduled memory requests"
	NodeMemLim   Column = "Scheduled memory limits"
	NodePods     Column = "Scheduled pods"
	Extended     Column = "Extended resources"
	Desired      Column = "Desired"
	Available    Column = "Available"
	IngressClass Column = "Class"
	Hosts        Column = "Hosts"
	Addresses    Column = "Addresses"
	APIGroup     Column = "API group"
	ObjectKind   Column = "Kind"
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
	switch kind {
	case resource.Pods:
		return []Column{Name, Namespace, Status, Ready, Restarts, CPU, CPURequest, CPULimit, CPUByReq, CPUByLimit,
			Memory, MemRequest, MemLimit, MemByReq, MemByLimit, Age}
	case resource.Nodes:
		return []Column{Name, Status, Roles, Version, NodeCPUUse, NodeMemUse, NodeCPU, NodeMemory,
			NodeCPUReq, NodeCPULim, NodeMemReq, NodeMemLim, NodePods, Extended, Age}
	case resource.Services:
		return []Column{Name, Namespace, ServiceType, ClusterIP, External, Ports, Endpoints, Age}
	case resource.Deployments:
		return []Column{Name, Namespace, Status, Ready, Desired, Available, Age}
	case resource.Ingresses:
		return []Column{Name, Namespace, IngressClass, Hosts, Addresses, Status, Age}
	case resource.Definitions:
		return []Column{Name, Status, APIGroup, ObjectKind, Age}
	default:
		return []Column{Name, Namespace, Status, Age}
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
			row.Node = metrics.NodeMeasures(object, sample, now)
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
	text := strings.ToLower(row.Name + " " + row.Namespace + " " + row.Status + " " + row.Field("Type") + " " + row.Field("Hosts") + " " + row.NodeName)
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
	case NodeCPUUse:
		return r.Node.CPU.Used
	case NodeMemUse:
		return r.Node.Memory.Used
	case Endpoints:
		if available(r.Endpoints.ReadCoverage) && !r.Endpoints.Partial {
			return metrics.Quantity(strconv.Itoa(r.Endpoints.Ready), metrics.Missing)
		}
	case NodeCPUReq, NodeCPULim, NodeMemReq, NodeMemLim, NodePods:
		if r.NodeInfo != nil {
			w := r.NodeInfo.Workloads
			if available(w.ReadCoverage) && !w.Partial {
				switch c {
				case NodeCPUReq:
					return workloadQuantity(w.Budget.Request.CPU)
				case NodeCPULim:
					return workloadQuantity(w.Budget.Limit.CPU)
				case NodeMemReq:
					return workloadQuantity(w.Budget.Request.Memory)
				case NodeMemLim:
					return workloadQuantity(w.Budget.Limit.Memory)
				case NodePods:
					return metrics.Quantity(strconv.Itoa(w.Pods), metrics.Missing)
				}
			}
		}
	case Ready, Desired, Available:
		return metrics.Quantity(r.Field(string(c)), metrics.Missing)

	}
	return metrics.Value{}
}

func available(coverage resource.ReadCoverage) bool {
	return coverage.Available || coverage.Partial
}

func workloadQuantity(value string) metrics.Value {
	if value == "" {
		value = "0"
	}
	return metrics.Quantity(value, metrics.Missing)
}

func (r Row) Text(c Column) string {
	switch c {
	case Name:
		return r.Name
	case Namespace:
		return r.Namespace
	case Status:
		return r.Status
	case Roles, Version, Extended:
		if r.NodeInfo == nil {
			return ""
		}
		switch c {
		case Roles:
			return r.NodeInfo.Roles
		case Version:
			return r.NodeInfo.Version
		case Extended:
			var parts []string
			for _, e := range r.NodeInfo.Extended {
				parts = append(parts, e.Name+" "+nonempty(e.Allocatable)+"/"+nonempty(e.Capacity))
			}
			return strings.Join(parts, ", ")
		}
	}
	return r.Field(string(c))
}

func nonempty(s string) string {
	if s == "" {
		return "—"
	}
	return s
}

func compare(a, b Row, opts Options) int {
	var order int
	switch opts.Sort {
	case Namespace, Status, ServiceType, ClusterIP, External, Ports, Roles, Version, Extended,
		IngressClass, Hosts, Addresses, APIGroup, ObjectKind:
		order = strings.Compare(a.Text(opts.Sort), b.Text(opts.Sort))
	case Restarts:
		order = cmp.Compare(a.Restarts, b.Restarts)
	case Age:
		if a.Created.IsZero() != b.Created.IsZero() {
			if a.Created.IsZero() {
				return 1
			}
			return -1
		}
		order = b.Created.Compare(a.Created)
	case Ready:
		if len(a.Containers)+len(b.Containers) > 0 {
			order = cmp.Compare(ready(a), ready(b))
		} else {
			order = compareNumber(a.Number(opts.Sort), b.Number(opts.Sort), opts.Descending)
			return numericTie(order, a, b)
		}
	case Name, "":
		order = strings.Compare(a.Name, b.Name)
	default:
		order = compareNumber(a.Number(opts.Sort), b.Number(opts.Sort), opts.Descending)
		return numericTie(order, a, b)
	}
	if opts.Descending {
		order = -order
	}
	return numericTie(order, a, b)
}

func compareNumber(a, b metrics.Value, descending bool) int {
	if a.Current() != b.Current() {
		if a.Current() {
			return -1
		}
		return 1
	}
	if !a.Current() {
		return 0
	}
	order := a.Compare(b)
	if descending {
		return -order
	}
	return order
}

func numericTie(order int, a, b Row) int {
	return cmp.Or(order, strings.Compare(a.Namespace, b.Namespace), strings.Compare(a.Name, b.Name), strings.Compare(a.UID, b.UID))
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
