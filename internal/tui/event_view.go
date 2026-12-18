package tui

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/openkubes/ok-fleet/internal/kube"
	"github.com/openkubes/ok-fleet/internal/resource"
)

func (m *Model) eventLines(o *operation) []string {
	out := []string{}
	if o.eventError != "" {
		out = append(out, "Events · "+safe(o.eventError))
	}
	if o.events.State != "" && o.events.State != kube.Responded {
		out = append(out, "Events · "+safe(string(o.events.State)))
	}
	if o.events.Truncated {
		out = append(out, "Partial event inventory")
	}
	if o.busy && o.events.State == "" {
		out = append(out, "Refreshing events…")
	}
	var rows []kube.Event
	query := strings.ToLower(o.filter.Value())
	for _, e := range o.events.Items {
		if (!o.warnings || e.Type == "Warning") && matchesText(query, e.Type, e.Reason, e.Message, e.Source, e.Name, e.Namespace) {
			rows = append(rows, e)
		}
	}
	slices.SortStableFunc(rows, func(a, b kube.Event) int {
		switch o.sort {
		case 1:
			if n := strings.Compare(a.Reason, b.Reason); n != 0 {
				return n
			}
		case 2:
			if n := cmp.Compare(b.Count, a.Count); n != 0 {
				return n
			}
		}
		return b.Last.Compare(a.Last)
	})
	if len(rows) == 0 && o.events.State == kube.Responded {
		return append(out, "No matching events")
	}
	for _, e := range rows {
		kind := safe(e.Type)
		if e.Type == "Warning" {
			kind = m.conditionStyle(resource.Degraded, kind)
		}
		out = append(out, fmt.Sprintf("%s  %s  ×%d  ·  %s/%s in %s", kind, safe(e.Reason), e.Count, safe(e.Kind), safe(e.Name), safe(e.Namespace)),
			"  First "+operationTime(e.First)+"  ·  Last "+operationTime(e.Last)+"  ·  Source "+safe(fieldValue(e.Source)))
		out = append(out, strings.Split(ansi.Wrap("  "+safe(e.Message), max(1, m.width), ""),
			"\n")...)
	}
	return out
}

func operationTime(t time.Time) string {
	if t.IsZero() {
		return "—"
	}
	return t.UTC().Format(time.RFC3339)
}

func (m *Model) describeLines(o *operation) []string {
	var body []string
	switch {
	case o.objectBusy:
		body = append(body, "Loading resource details…")
	case o.objectError != "":
		body = append(body, safe(o.objectError))
	case o.object.State != kube.Responded:
		body = append(body, safe(string(o.object.State)))
	default:
		obj := o.object.Object
		body = append(body, "UID   "+safe(obj.UID), "Status   "+safe(fieldValue(obj.Status)),
			"Created   "+operationTime(obj.Created))
		for _, f := range obj.Fields {
			if f.Value != "" {
				body = append(body, safe(f.Label)+"   "+safe(f.Value))
			}
		}
		if len(obj.Checks) > 0 {
			body = append(body, m.section("Conditions"))
		}
		for _, c := range obj.Checks {
			body = append(body, safe(c.Type)+"  "+safe(c.Status)+"  "+safe(c.Reason))
			if c.Message != "" {
				body = append(body, "  "+safe(c.Message))
			}
		}
		if len(obj.Containers) > 0 {
			body = append(body, m.section("Containers"))
		}
		for _, c := range obj.Containers {
			body = append(body, fmt.Sprintf("%s  ·  %s  ·  %s %s  ·  restarts %d", safe(c.Name), safe(c.Role), safe(c.State), safe(c.Reason), c.Restarts))
			if c.Termination != nil {
				body = append(body, terminationLine("Current termination", c.Termination))
			}
			if c.LastTermination != nil {
				body = append(body, terminationLine("Last termination", c.LastTermination))
			}
		}
	}
	body = strings.Split(ansi.Wrap(strings.Join(body, "\n"), max(1, m.width), ""), "\n")
	body = append(body, m.section("Related events"))
	return append(body, m.eventLines(o)...)
}

func terminationLine(label string, t *resource.Termination) string {
	return fmt.Sprintf("  %s  ·  %s  ·  exit %d  ·  %s", label, safe(fieldValue(t.Reason)), t.ExitCode, operationTime(t.Finished))
}
