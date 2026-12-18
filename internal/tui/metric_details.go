package tui

import (
	"fmt"
	"strings"

	"github.com/openkubes/ok-fleet/internal/metrics"
	"github.com/openkubes/ok-fleet/internal/resource"
)

func (m *Model) metricDetails(width int) []string {
	b := m.browser
	o := b.details.Object
	switch b.collection.Kind {
	case resource.Pods:
		report := metrics.Pod(o, b.details.PodMetrics, m.now())
		out := []string{"", m.accent("POD METRICS"), metricState(b.details.PodMetrics.State, b.details.PodMetrics.Partial),
			fmt.Sprintf("Sample age %s  ·  observed CPU %d/%d  ·  memory %d/%d",
				age(m.now(), report.SampleAt), report.ObservedCPU, report.Expected, report.ObservedMemory, report.Expected)}
		out = append(out, m.metricRows(report.CPU, report.Memory, width)...)
		if o.Budget != (resource.Budget{}) {
			out = append(out, "Pod-level budget  ·  "+budgetLine(o.Budget))
		}
		if o.Overhead != (resource.Amounts{}) {
			out = append(out, "Pod overhead  ·  "+amountLine(o.Overhead))
		}
		if len(o.Containers) > 0 {
			c := o.Containers[min(b.container, len(o.Containers)-1)]
			selected := report.Containers[c.Name]
			out = append(out, "", m.accent("CONTAINER  ·  "+safe(c.Name)), c.Role+"  ·  "+c.State)
			out = append(out, m.metricRows(selected.CPU, selected.Memory, width)...)
			for _, bar := range []struct {
				label string
				value metrics.Value
			}{{"CPU limit", selected.CPU.ByLimit}, {"MEM limit", selected.Memory.ByLimit}} {
				if bar.value.Current() {
					blocks := 0
					for i := 1; i <= 20; i++ {
						if bar.value.AtLeast(int64(i * 5)) {
							blocks++
						}
					}
					out = append(out, bar.label+"  ["+strings.Repeat("#", blocks)+strings.Repeat(".", 20-blocks)+"]  "+m.ratioText(bar.value))
				}
			}
		}
		return out
	case resource.Nodes:
		report := metrics.NodeReport{}
		report.Add(o, b.details.NodeMetrics.Samples[o.Name], m.now())
		return []string{"", m.accent("NODE UTILIZATION"), metricState(string(b.details.NodeMetrics.State), b.details.NodeMetrics.Partial),
			fmt.Sprintf("CPU  %s / %s allocatable  ·  %s", report.CPU.Used.CPU(),
				metrics.Quantity(o.Allocatable.CPU, metrics.Unset).CPU(), m.ratioText(report.CPU.Percent())),
			fmt.Sprintf("MEM  %s / %s allocatable  ·  %s", report.Memory.Used.Memory(),
				metrics.Quantity(o.Allocatable.Memory, metrics.Unset).Memory(), m.ratioText(report.Memory.Percent()))}
	default:
		return nil
	}
}

func (m *Model) metricRows(cpu, mem metrics.Measure, width int) []string {
	if width < 56 {
		return []string{
			fmt.Sprintf("CPU %s / %s req / %s lim", cpu.Usage.CPU(), cpu.Request.CPU(), cpu.Limit.CPU()),
			fmt.Sprintf("    %s req  ·  %s lim", m.ratioText(cpu.ByRequest), m.ratioText(cpu.ByLimit)),
			fmt.Sprintf("MEM %s / %s req / %s lim", mem.Usage.Memory(), mem.Request.Memory(), mem.Limit.Memory()),
			fmt.Sprintf("    %s req  ·  %s lim", m.ratioText(mem.ByRequest), m.ratioText(mem.ByLimit)),
		}
	}
	return []string{
		"     " + cell("USAGE", 10) + cell("REQUEST", 10) + cell("LIMIT", 10) + cell("%REQUEST", 11) + "%LIMIT",
		"CPU  " + cell(cpu.Usage.CPU(), 10) + cell(cpu.Request.CPU(), 10) + cell(cpu.Limit.CPU(), 10) +
			m.ratioCell(cpu.ByRequest, 11) + m.ratioText(cpu.ByLimit),
		"MEM  " + cell(mem.Usage.Memory(), 10) + cell(mem.Request.Memory(), 10) + cell(mem.Limit.Memory(), 10) +
			m.ratioCell(mem.ByRequest, 11) + m.ratioText(mem.ByLimit),
	}
}

func (m *Model) ratioText(v metrics.Value) string {
	text, condition := m.utilization(v)
	return m.conditionStyle(condition, text)
}

func (m *Model) ratioCell(v metrics.Value, width int) string {
	text, condition := m.utilization(v)
	return m.conditionStyle(condition, cell(text, width))
}

func budgetLine(b resource.Budget) string {
	return "request " + amountLine(b.Request) + "  ·  limit " + amountLine(b.Limit)
}

func amountLine(a resource.Amounts) string {
	return metrics.Quantity(a.CPU, metrics.Unset).CPU() + " CPU / " + metrics.Quantity(a.Memory, metrics.Unset).Memory() + " memory"
}
