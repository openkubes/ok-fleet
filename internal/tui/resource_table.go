package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/openkubes/ok-fleet/internal/metrics"
	"github.com/openkubes/ok-fleet/internal/query"
	"github.com/openkubes/ok-fleet/internal/resource"
)

func requiredRatio(c query.Column) bool {
	switch c {
	case query.CPUByReq, query.CPUByLimit, query.MemByReq, query.MemByLimit:
		return true
	default:
		return false
	}
}

func resourceColumns(collection resource.Collection, scoped, absolute, compact bool) []tableColumn {
	cols := []tableColumn{{query.Name, "NAME", 14}}
	if d, ok := collection.Definition(); ok && d.Namespaced && !scoped && (!compact || absolute || collection.Kind != resource.Pods) {
		cols = append(cols, tableColumn{query.Namespace, "NS", 12})
	}
	status := tableColumn{query.Status, "STATUS", 14}
	age := tableColumn{query.Age, "AGE", 11}
	switch collection.Kind {
	case resource.Pods:
		restarts := tableColumn{query.Restarts, "RST", 6}
		ratios := []tableColumn{{query.CPUByReq, "%C/R", 8}, {query.CPUByLimit, "%C/L", 8},
			{query.MemByReq, "%M/R", 8}, {query.MemByLimit, "%M/L", 8}}
		if absolute {
			return append(cols, tableColumn{query.CPU, "CPU", 8}, tableColumn{query.CPURequest, "C REQ", 8},
				tableColumn{query.CPULimit, "C LIMIT", 9}, tableColumn{query.Memory, "MEM", 8},
				tableColumn{query.MemRequest, "M REQ", 8}, tableColumn{query.MemLimit, "M LIMIT", 9}, status, restarts, age)
		}
		if compact {
			cols = append(cols, ratios...)
			if !scoped {
				cols = append(cols, tableColumn{query.Namespace, "NS", 11})
			}
			return append(cols, status, age, restarts, tableColumn{query.CPU, "CPU", 8}, tableColumn{query.Memory, "MEM", 8},
				tableColumn{query.Ready, "RDY", 6})
		}
		return append(cols, tableColumn{query.Ready, "RDY", 6}, status, restarts,
			tableColumn{query.CPU, "CPU", 8}, ratios[0], ratios[1], tableColumn{query.Memory, "MEM", 8}, ratios[2], ratios[3], age)
	case resource.Services:
		ready := tableColumn{query.Endpoints, "READY EP", 10}
		serviceType := tableColumn{query.ServiceType, "TYPE", 14}
		cluster := tableColumn{query.ClusterIP, "CLUSTER IP", 17}
		ports := tableColumn{query.Ports, "PORTS", 22}
		external := tableColumn{query.External, "EXTERNAL", 22}
		if compact {
			return append(cols, serviceType, ready, ports, age, cluster, external)
		}
		return append(cols, serviceType, cluster, external, ports, ready, age)
	case resource.Nodes:
		roles := tableColumn{query.Roles, "ROLES", 17}
		version := tableColumn{query.Version, "KUBELET", 14}
		pods := tableColumn{query.NodePods, "PODS/A", 12}
		extended := tableColumn{query.Extended, "EXTENDED A/C", 28}
		use := []tableColumn{{query.NodeCPUUse, "CPU USED/A", 15}, {query.NodeMemUse, "MEM USED/A GiB", 17}}
		ratios := []tableColumn{{query.NodeCPU, "CPU/A", 8}, {query.NodeMemory, "MEM/A", 8}}
		if absolute {
			return append(cols, tableColumn{query.NodeCPUReq, "CPU REQ", 12}, tableColumn{query.NodeCPULim, "CPU LIM", 12},
				tableColumn{query.NodeMemReq, "MEM REQ", 12}, tableColumn{query.NodeMemLim, "MEM LIM", 12}, pods, extended, status, age, roles, version)
		}
		cols = append(cols, status)
		if compact {
			cols = append(cols, ratios...)
			cols = append(cols, pods)
			cols = append(cols, use...)
			return append(cols, roles, age, version, extended)
		}
		cols = append(cols, roles, version, use[0], ratios[0], use[1], ratios[1])
		return append(cols, pods, age, extended)
	case resource.Deployments:
		return append(cols, status, tableColumn{query.Ready, "READY", 8},
			tableColumn{query.Desired, "DESIRED", 10}, tableColumn{query.Available, "AVAILABLE", 12}, age)
	case resource.Ingresses:
		return append(cols, tableColumn{query.IngressClass, "CLASS", 14},
			tableColumn{query.Hosts, "HOSTS", 24}, tableColumn{query.Addresses, "ADDRESSES", 20}, age, status)
	case resource.Definitions:
		return append(cols, tableColumn{query.APIGroup, "API GROUP", 24},
			tableColumn{query.ObjectKind, "KIND", 16}, status, age)
	default:
		return append(cols, status, age)
	}
}

func (m *Model) tableColumns(width int) []tableColumn {
	b := m.browser
	// At compact widths, the four ratios take precedence over ancillary
	// columns. Arrow keys keep every field accessible on narrow terminals.
	scoped := b.scope.Namespace != ""
	compact := width < 104
	if scoped {
		compact = width < 92
	}
	alternate := b.collection.Kind == resource.Pods && b.absolute || b.collection.Kind == resource.Nodes && b.nodeWorkloads
	cols := resourceColumns(b.collection, scoped, alternate, compact)
	var visible []tableColumn
	for _, col := range cols {
		if b.hidden[col.id] && !requiredRatio(col.id) {
			continue
		}
		if col.id == query.Name {
			if compact && b.collection.Kind == resource.Pods && !b.absolute {
				col.width = min(col.width, max(9, width-35))
			}
			col.width = min(col.width, max(1, width-3))
		}
		visible = append(visible, col)
	}
	var longest int
	for _, row := range b.table {
		longest = max(longest, ansi.StringWidth(safe(row.Name)))
	}
	fitName(visible, width, b.columnOffset, longest)
	return visible
}

func (m *Model) resourceCell(r query.Row, c tableColumn) string {
	switch c.id {
	case query.Status:
		status := r.Status
		if r.Condition == resource.Degraded && status == "Running" {
			status = "Degraded"
		}
		return m.conditionStyle(r.Condition, tableCell(status, c.width))
	case query.Age:
		return tableCell(age(m.now(), r.Created), c.width)
	case query.Restarts:
		value := fmt.Sprint(r.Restarts)
		if r.Restarts > 0 {
			return m.conditionStyle(resource.Degraded, tableCell(value+"!", c.width))
		}
		return tableCell(value, c.width)
	case query.CPUByReq, query.CPUByLimit, query.MemByReq, query.MemByLimit, query.NodeCPU, query.NodeMemory:
		value, condition := m.utilization(r.Number(c.id))
		return m.conditionStyle(condition, tableCell(value, c.width))
	default:
		return tableCell(tableValue(r, c.id), c.width)
	}
}

func tableValue(r query.Row, c query.Column) string {
	switch c {
	case query.CPU, query.CPURequest, query.CPULimit:
		return r.Number(c).CPU()
	case query.Memory, query.MemRequest, query.MemLimit:
		return r.Number(c).Memory()
	case query.Endpoints:
		return endpointsText(r.Endpoints)
	case query.NodeCPUUse:
		return r.Node.CPU.Used.Cores() + "/" + r.Node.CPU.Allocated.Cores()
	case query.NodeMemUse:
		return inGiB(r.Node.Memory.Used) + "/" + inGiB(r.Node.Memory.Allocated)
	case query.NodePods:
		if n := r.NodeInfo; n != nil {
			count := "N/A"
			if n.Workloads.Available || n.Workloads.Partial {
				count = fmt.Sprint(n.Workloads.Pods) + incompleteMark(n.Workloads.ReadCoverage)
			}
			return count + "/" + fieldValue(n.AllocatablePods)
		}
	case query.NodeCPUReq, query.NodeCPULim, query.NodeMemReq, query.NodeMemLim:
		if n := r.NodeInfo; n != nil {
			return workloadCell(n.Workloads, c)
		}
	default:
		return fieldValue(r.Text(c))
	}
	return "N/A"
}

func inGiB(v metrics.Value) string { return strings.TrimSuffix(v.GiB(), " GiB") }

func incompleteMark(coverage resource.ReadCoverage) string {
	if coverage.Partial {
		return "*"
	}
	return ""
}

func endpointsText(e resource.Endpoints) string {
	if !e.Available && !e.Partial {
		return "N/A"
	}
	return fmt.Sprintf("%d/%d%s", e.Ready, e.Total, incompleteMark(e.ReadCoverage))
}

func workloadCell(w resource.Workloads, c query.Column) string {
	if !w.Available && !w.Partial {
		return "N/A"
	}
	mark := incompleteMark(w.ReadCoverage)
	switch c {
	case query.NodeCPUReq:
		return budgetQuantity(w.Budget.Request.CPU).Cores() + mark
	case query.NodeCPULim:
		return budgetQuantity(w.Budget.Limit.CPU).Cores() + mark
	case query.NodeMemReq:
		return budgetQuantity(w.Budget.Request.Memory).Memory() + mark
	default:
		return budgetQuantity(w.Budget.Limit.Memory).Memory() + mark
	}
}

func budgetQuantity(raw string) metrics.Value {
	if raw == "" {
		raw = "0"
	}
	return metrics.Quantity(raw, metrics.Missing)
}

func fieldValue(value string) string {
	if value == "" {
		return "—"
	}
	return value
}
