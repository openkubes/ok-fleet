package tui

import (
	"fmt"

	"github.com/openkubes/ok-fleet/internal/metrics"
	"github.com/openkubes/ok-fleet/internal/resource"
)

func (m *Model) metricDetails(width int) []string {
	b := m.browser
	o := b.details.Object
	switch b.collection.Kind {
	case resource.Pods:
		report := metrics.Pod(o, b.details.PodMetrics, m.now())
		out := []string{m.section("Pod utilization"), metricState(b.details.PodMetrics.State, b.details.PodMetrics.Partial),
			fmt.Sprintf("Sample age %s  ·  observed CPU %d/%d  ·  memory %d/%d",
				age(m.now(), report.SampleAt), report.ObservedCPU, report.Expected, report.ObservedMemory, report.Expected)}
		out = append(out, m.podBars(report.CPU, report.Memory, width)...)
		out = append(out, m.section("Requests and limits"))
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
			out = append(out, m.section("Container  ·  ")+safe(c.Name), c.Role+"  ·  "+c.State)
			out = append(out, m.podBars(selected.CPU, selected.Memory, width)...)
			out = append(out, m.metricRows(selected.CPU, selected.Memory, width)...)
		}
		return out
	case resource.Nodes:
		report := metrics.NodeMeasures(o, b.details.NodeMetrics.Samples[o.Name], m.now())
		out := []string{m.section("Node utilization")}
		if info := metricState(string(b.details.NodeMetrics.State), b.details.NodeMetrics.Partial); info != "" {
			out = append(out, m.muted(info))
		}
		out = append(out, m.bar(utilizationBar{Label: "CPU", Basis: "cores allocatable", Used: report.CPU.Used,
			Total: report.CPU.Allocated, Format: metrics.Value.Cores}, width)...)
		out = append(out, m.bar(utilizationBar{Label: "MEM", Basis: "allocatable", Used: report.Memory.Used,
			Total: report.Memory.Allocated, Format: metrics.Value.GiB}, width)...)
		return out
	default:
		return nil
	}
}

func (m *Model) podBars(cpu, memory metrics.Measure, width int) []string {
	var lines []string
	for _, data := range []struct {
		label string
		m     metrics.Measure
		unit  func(metrics.Value) string
	}{{"CPU", cpu, metrics.Value.CPU}, {"MEM", memory, metrics.Value.Memory}} {
		basis, total := "limit", data.m.Limit
		if !total.Positive() && data.m.Request.Positive() {
			basis, total = "request", data.m.Request
		}
		lines = append(lines, m.bar(utilizationBar{Label: data.label + " " + basis, Basis: basis,
			Used: data.m.Usage, Total: total, Format: data.unit}, width)...)
	}
	return lines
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
