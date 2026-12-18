package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/openkubes/ok-fleet/internal/kube"
	"github.com/openkubes/ok-fleet/internal/query"
	"github.com/openkubes/ok-fleet/internal/resource"
)

type tableMenu uint8

const (
	noMenu tableMenu = iota
	sortMenu
	quickMenu
	columnsMenu
)

func (m *Model) rebuildTable() {
	b := m.browser
	var key resource.Key
	if b.selected < len(b.table) {
		key = b.table[b.selected].Key
	} else if b.selected < len(b.inventory.Objects) {
		key = b.inventory.Objects[b.selected].Key
	}
	b.table, b.expire = query.Rows(b.collection.Kind, b.inventory.Objects, b.inventory.PodMetrics,
		b.inventory.NodeMetrics.Samples, m.now(), b.options)
	b.selected = 0
	for i, row := range b.table {
		if row.Key == key {
			b.selected = i
			break
		}
	}
}

func (m *Model) tableKey(msg tea.KeyPressMsg) (tea.Cmd, bool) {
	b := m.browser
	if b.inside || b.editNamespace {
		return nil, false
	}
	key := msg.String()
	if b.filter.Focused() {
		switch key {
		case "esc":
			b.options.Text = ""
			b.filter.SetValue("")
			b.filter.Blur()
			m.rebuildTable()
		case "enter":
			b.filter.Blur()
		default:
			return m.updateInput(msg), true
		}
		return nil, true
	}
	if b.menu != noMenu {
		length := len(m.tableChoices())
		switch key {
		case "esc":
			b.menu = noMenu
		case "up", "k":
			b.menuIndex = max(0, b.menuIndex-1)
		case "down", "j":
			b.menuIndex = min(max(0, length-1), b.menuIndex+1)
		case "d":
			if b.menu == sortMenu {
				b.options.Descending = !b.options.Descending
				m.rebuildTable()
			}
		case "enter", "space":
			if length == 0 {
				break
			}
			switch b.menu {
			case sortMenu:
				b.options.Sort = query.Columns(b.collection.Kind)[b.menuIndex]
				b.menu = noMenu
			case quickMenu:
				b.options.Quick = m.quickChoices()[b.menuIndex]
				b.menu = noMenu
			case columnsMenu:
				col := m.columnChoices()[b.menuIndex]
				b.hidden[col] = !b.hidden[col]
				b.columnOffset = 0
			}
			m.rebuildTable()
		}
		return nil, true
	}
	switch key {
	case "/":
		return b.filter.Focus(), true
	case "s":
		b.menu, b.menuIndex = sortMenu, 0
	case "p":
		b.menu, b.menuIndex = quickMenu, 0
	case "w":
		b.menu, b.menuIndex = columnsMenu, 0
	case "left", "right":
		_, width := m.cols()
		all := m.tableColumns(width)
		_, more := visibleColumns(all, width, b.columnOffset)
		if key == "left" {
			b.columnOffset = max(0, b.columnOffset-1)
		} else if more {
			b.columnOffset++
		}
	case "m":
		if b.collection.Kind == resource.Pods {
			b.absolute = !b.absolute
			b.columnOffset = 0
		}
	default:
		return nil, false
	}
	return nil, true
}

func (m *Model) quickChoices() []query.Quick {
	if m.browser.collection.Kind == resource.Pods {
		return query.QuickFilters()
	}
	return []query.Quick{query.None, query.Unhealthy}
}

func (m *Model) columnChoices() []query.Column {
	return query.Columns(m.browser.collection.Kind)[1:]
}

func (m *Model) tableChoices() []string {
	b := m.browser
	var choices []string
	switch b.menu {
	case sortMenu:
		for _, col := range query.Columns(b.collection.Kind) {
			prefix := "  "
			if col == b.options.Sort {
				prefix = "• "
			}
			choices = append(choices, prefix+string(col))
		}
	case quickMenu:
		for _, quick := range m.quickChoices() {
			label := string(quick)
			if quick == query.None {
				label = "Clear quick filter"
			}
			if quick == query.CPUNear || quick == query.MemoryNear {
				label += fmt.Sprintf(" (≥%d%%)", b.options.NearLimit)
			}
			choices = append(choices, label)
		}
	case columnsMenu:
		for _, col := range m.columnChoices() {
			on := "[x] "
			if b.hidden[col] {
				on = "[ ] "
			}
			choices = append(choices, on+string(col))
		}
	}
	return choices
}

func (m *Model) tableMenuLines(height int) []string {
	b := m.browser
	title := "Sort column · d Toggles direction"
	switch b.menu {
	case quickMenu:
		title = "Quick filter"
	case columnsMenu:
		title = "Columns · Enter toggles visibility"
	}
	out := []string{m.accent(title)}
	choices := m.tableChoices()
	start, end := selectedRange(b.menuIndex, len(choices), max(1, height-1))
	for i := start; i < end; i++ {
		line := "   " + choices[i]
		if i == b.menuIndex {
			line = m.accent(" › " + choices[i])
		}
		out = append(out, line)
	}
	return out
}

func (m *Model) tableSummary(width int) []string {
	b := m.browser
	direction := "ASC"
	if b.options.Descending {
		direction = "DESC"
	}
	out := []string{m.muted(fmt.Sprintf("Sort %s %s", b.options.Sort, direction))}
	if b.filter.Focused() {
		b.filter.SetWidth(max(1, width-11))
		out = append(out, b.filter.View())
	} else if b.options.Text != "" {
		out = append(out, "Filter "+safe(b.options.Text))
	}
	if b.options.Quick != query.None {
		out = append(out, "Quick  "+string(b.options.Quick))
	}
	var state string
	switch b.collection.Kind {
	case resource.Pods:
		state = metricState(b.inventory.PodMetrics.State, b.inventory.PodMetrics.Partial)
	case resource.Nodes:
		state = metricState(string(b.inventory.NodeMetrics.State), b.inventory.NodeMetrics.Partial)
	}
	if state != "" {
		out = append(out, m.muted(state))
	}
	_, more := visibleColumns(m.tableColumns(width), width, b.columnOffset)
	if more || b.columnOffset > 0 {
		out = append(out, m.muted("← → Scroll columns"))
	}
	return out
}

func metricState(state string, partial bool) string {
	switch {
	case state == "":
		return ""
	case state == string(kube.Responded) && !partial:
		return "Metrics  ·  60s freshness  ·  ~ stale"
	case state == string(kube.Responded):
		return "Metrics  ·  partial response"
	case partial:
		return "Metrics  ·  partial response, " + state
	default:
		return "Metrics  ·  " + state
	}
}

type tableColumn struct {
	id    query.Column
	label string
	width int
}

func (m *Model) tableColumns(width int) []tableColumn {
	b := m.browser
	nameWidth, nsWidth := max(12, width/2), max(8, width/5)
	var cols []tableColumn
	switch b.collection.Kind {
	case resource.Pods:
		if width >= 90 {
			cols = []tableColumn{{query.Namespace, "NS", 10}, {query.Name, "NAME", 14}}
			if b.absolute {
				cols = append(cols, tableColumn{query.CPU, "CPU", 8}, tableColumn{query.CPURequest, "C REQ", 8},
					tableColumn{query.CPULimit, "C LIMIT", 8}, tableColumn{query.Memory, "MEM", 8},
					tableColumn{query.MemRequest, "M REQ", 8}, tableColumn{query.MemLimit, "M LIMIT", 8})
			} else {
				cols = append(cols, tableColumn{query.Ready, "RDY", 5}, tableColumn{query.Status, "STATUS", 9},
					tableColumn{query.Restarts, "RST", 4}, tableColumn{query.CPU, "CPU", 7},
					tableColumn{query.CPUByReq, "%C/R", 8}, tableColumn{query.CPUByLimit, "%C/L", 8},
					tableColumn{query.Memory, "MEM", 7}, tableColumn{query.MemByReq, "%M/R", 8},
					tableColumn{query.MemByLimit, "%M/L", 8})
			}
		} else if !b.absolute {
			cols = []tableColumn{{query.Namespace, "NS", 8}, {query.Name, "NAME", 12}, {query.CPU, "CPU", 7},
				{query.CPUByReq, "%C/R", 8}, {query.CPUByLimit, "%C/L", 8}, {query.Memory, "MEM", 7},
				{query.MemByReq, "%M/R", 8}, {query.MemByLimit, "%M/L", 8}}
		} else {
			cols = []tableColumn{{query.Name, "NAME", 13}, {query.CPU, "CPU", 8}, {query.CPURequest, "C REQ", 8},
				{query.CPULimit, "C LIMIT", 8}, {query.Memory, "MEM", 8}, {query.MemRequest, "M REQ", 8},
				{query.MemLimit, "M LIMIT", 8}}
		}
	case resource.Nodes:
		cols = []tableColumn{{query.Name, "NAME", max(10, width-36)}, {query.Status, "STATUS", 10},
			{query.NodeCPU, "CPU/ALLOC", 12}, {query.NodeMemory, "MEM/ALLOC", 11}}
	default:
		cols = []tableColumn{{query.Name, "NAME", nameWidth}, {query.Namespace, "NAMESPACE", nsWidth}, {query.Status, "STATUS", 18}}
	}
	var visible []tableColumn
	for _, c := range cols {
		if !b.hidden[c.id] {
			visible = append(visible, c)
		}
	}
	return visible
}

func tableValue(r query.Row, c query.Column) string {
	switch c {
	case query.Name:
		return r.Name
	case query.Namespace:
		return r.Namespace
	case query.Status:
		return r.Status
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

func (m *Model) tableLines(width, height int) []string {
	b := m.browser
	cols, _ := visibleColumns(m.tableColumns(width), width, b.columnOffset)
	header := "   "
	for _, col := range cols {
		header += cell(col.label, col.width)
	}
	out := []string{m.muted(header)}
	start, end := selectedRange(b.selected, len(b.table), max(1, height-1))
	for i := start; i < end; i++ {
		var line strings.Builder
		for _, col := range cols {
			line.WriteString(cell(tableValue(b.table[i], col.id), col.width))
		}
		if i == b.selected {
			out = append(out, m.accent(" › "+line.String()))
		} else {
			out = append(out, "   "+line.String())
		}
	}
	return out
}

// Keep the object name visible while scrolling numeric columns.
func visibleColumns(cols []tableColumn, width, offset int) ([]tableColumn, bool) {
	remaining := width - 3
	var visible, values []tableColumn
	for _, c := range cols {
		if c.id == query.Name {
			visible = append(visible, c)
			remaining -= c.width
		} else {
			values = append(values, c)
		}
	}
	start := min(offset, max(0, len(values)-1))
	for _, c := range values[start:] {
		if c.width > remaining {
			return visible, true
		}
		remaining -= c.width
		visible = append(visible, c)
	}
	return visible, false
}
