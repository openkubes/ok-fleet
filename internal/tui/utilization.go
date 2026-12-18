package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/openkubes/ok-fleet/internal/metrics"
	"github.com/openkubes/ok-fleet/internal/resource"
)

type utilizationBar struct {
	Label, Basis string
	Used, Total  metrics.Value
	Format       func(metrics.Value) string
	Partial      bool
}

func (m *Model) utilization(v metrics.Value) (string, resource.Condition) {
	switch {
	case v.AtLeast(m.utilCritical):
		return v.Percent() + "!!", resource.Failed
	case v.AtLeast(m.utilWarning):
		return v.Percent() + "!", resource.Degraded
	case v.Current():
		return v.Percent(), resource.Healthy
	default:
		return v.Percent(), resource.Neutral
	}
}

func (m *Model) bar(b utilizationBar, width int) []string {
	ratio := metrics.Ratio(b.Used, b.Total)
	numeric, tone := m.utilization(ratio)
	heading := b.Label + "  " + m.conditionStyle(tone, numeric)
	if remaining := width - ansi.StringWidth(b.Label+numeric) - 6; ratio.Number != nil && remaining >= 5 {
		size := min(remaining, 36)
		n := 0
		// Stale observations retain their number for display. Only the fill
		// calculation treats them as current, leaving their neutral style intact.
		fill := ratio
		fill.State = metrics.Valid
		for i := 1; i <= size; i++ {
			if fill.AtLeast(int64((i*100 + size - 1) / size)) {
				n++
			}
		}
		solid, empty := "█", "░"
		if m.ascii {
			solid, empty = "#", "."
		}
		graph := m.conditionStyle(tone, strings.Repeat(solid, n)) + m.muted(strings.Repeat(empty, size-n))
		heading = b.Label + "  [" + graph + "]  " + m.conditionStyle(tone, numeric)
	}
	caption := b.Format(b.Used) + " / " + b.Format(b.Total) + " " + b.Basis
	if b.Partial && ratio.State != metrics.Partial {
		caption += " · incomplete coverage"
	}
	return []string{heading, m.muted("     " + caption)}
}

func age(now, stamp time.Time) string {
	if stamp.IsZero() {
		return "—"
	}
	d := max(0, now.Sub(stamp)) / time.Second
	switch {
	case d >= 86400:
		return fmt.Sprintf("%dd %dh", d/86400, d%86400/3600)
	case d >= 3600:
		return fmt.Sprintf("%dh %dm", d/3600, d%3600/60)
	case d >= 60:
		return fmt.Sprintf("%dm %ds", d/60, d%60)
	default:
		return fmt.Sprintf("%ds", d)
	}
}

func (m *Model) section(title string) string { return m.accent(strings.ToUpper(title)) }
