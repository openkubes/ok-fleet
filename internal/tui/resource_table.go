package tui

import (
	"fmt"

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
	status := tableColumn{query.Status, "STATUS", 15}
	switch collection.Kind {
	case resource.Pods:
		if absolute {
			return append(cols, tableColumn{query.CPU, "CPU", 8}, tableColumn{query.CPURequest, "C REQ", 8},
				tableColumn{query.CPULimit, "C LIMIT", 9}, tableColumn{query.Memory, "MEM", 8},
				tableColumn{query.MemRequest, "M REQ", 8}, tableColumn{query.MemLimit, "M LIMIT", 9}, status)
		}
		if compact {
			cols = append(cols,
				tableColumn{query.CPUByReq, "%C/R", 8}, tableColumn{query.CPUByLimit, "%C/L", 8},
				tableColumn{query.MemByReq, "%M/R", 8}, tableColumn{query.MemByLimit, "%M/L", 8})
			if !scoped {
				cols = append(cols, tableColumn{query.Namespace, "NS", 11})
			}
			return append(cols, status, tableColumn{query.CPU, "CPU", 8}, tableColumn{query.Memory, "MEM", 8},
				tableColumn{query.Ready, "RDY", 6}, tableColumn{query.Restarts, "RST", 6})
		}
		return append(cols, tableColumn{query.Ready, "RDY", 6}, status, tableColumn{query.Restarts, "RST", 6},
			tableColumn{query.CPU, "CPU", 8}, tableColumn{query.CPUByReq, "%C/R", 8},
			tableColumn{query.CPUByLimit, "%C/L", 8}, tableColumn{query.Memory, "MEM", 8},
			tableColumn{query.MemByReq, "%M/R", 8}, tableColumn{query.MemByLimit, "%M/L", 8})
	case resource.Nodes:
		return append(cols, status, tableColumn{query.NodeCPU, "CPU/ALLOC", 12}, tableColumn{query.NodeMemory, "MEM/ALLOC", 12})
	default:
		return append(cols, status)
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
	cols := resourceColumns(b.collection, scoped, b.absolute, compact)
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

func (m *Model) utilization(v metrics.Value) (string, resource.Condition) {
	switch {
	case v.AtLeast(m.utilCritical):
		return v.Percent() + "!!", resource.Failed
	case v.AtLeast(m.utilWarning):
		return v.Percent() + "!", resource.Degraded
	default:
		return v.Percent(), resource.Neutral
	}
}

func (m *Model) resourceCell(r query.Row, c tableColumn) string {
	switch c.id {
	case query.Status:
		status := r.Status
		if r.Condition == resource.Degraded && status == "Running" {
			status = "Degraded"
		}
		return m.conditionStyle(r.Condition, tableCell(status, c.width))
	case query.CPUByReq, query.CPUByLimit, query.MemByReq, query.MemByLimit, query.NodeCPU, query.NodeMemory:
		value, condition := m.utilization(r.Number(c.id))
		return m.conditionStyle(condition, tableCell(value, c.width))
	default:
		return tableCell(tableValue(r, c.id), c.width)
	}
}

func tableValue(r query.Row, c query.Column) string {
	switch c {
	case query.Name:
		return r.Name
	case query.Namespace:
		return r.Namespace
	case query.Restarts:
		return fmt.Sprint(r.Restarts)
	case query.Ready:
		for _, f := range r.Fields {
			if f.Label == "Ready" {
				return f.Value
			}
		}
		return "—"
	case query.CPU, query.CPURequest, query.CPULimit:
		return r.Number(c).CPU()
	case query.Memory, query.MemRequest, query.MemLimit:
		return r.Number(c).Memory()
	default:
		return r.Number(c).Percent()
	}
}
