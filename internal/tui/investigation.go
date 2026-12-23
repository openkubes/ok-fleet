package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/openkubes/ok-fleet/internal/fleet"
	"github.com/openkubes/ok-fleet/internal/resource"
)

type investigationSelection struct {
	fleet fleet.ID
	kind  resource.Kind
	key   resource.Key
}

type investigationBinding struct {
	target  investigationTarget
	session string // opaque local identity epoch, never a credential
}

// No production composition supplies this seam until the native UAM profile
// and private route are qualified. Binding is a local, nonblocking check;
// server-side operation, target and model-release authorization still apply.
type investigationClient interface {
	bind(investigationSelection) (investigationBinding, bool)
	investigate(context.Context, investigationSelection, investigationBinding) (investigationResponse, error)
}

// Native sign-in completes before an investigation is bound to the renewed session.
type investigationPreparer interface {
	prepare(context.Context, investigationSelection, investigationBinding) (investigationBinding, error)
}

type investigationView struct {
	preparing bool
	selection investigationSelection
	binding   investigationBinding
	ctx       context.Context
	cancel    context.CancelFunc
	started   time.Time
	report    investigationReport
	message   string
}

type investigationPrepared struct {
	view    *investigationView
	binding investigationBinding
	err     error
}

type investigationReply struct {
	view     *investigationView
	response investigationResponse
	err      error
}

func (m *Model) boundInvestigation() (investigationSelection, investigationBinding, bool) {
	collection, key, selected := m.selectedObject()
	fleetID := m.activeID()
	if m.diagnostics == nil || !selected || fleetID == (fleet.ID{}) ||
		collection.Kind != resource.Deployments {
		return investigationSelection{}, investigationBinding{}, false
	}
	selection := investigationSelection{fleet: fleetID, kind: collection.Kind, key: key}
	binding, ok := m.diagnostics.bind(selection)
	return selection, binding, ok && binding.session != "" && binding.target.Cluster != "" &&
		binding.target.Namespace != "" && binding.target.Namespace == key.Namespace &&
		binding.target.Workload != "" && binding.target.Workload == key.Name
}

func (m *Model) startInvestigation() tea.Cmd {
	selection, binding, ok := m.boundInvestigation()
	if !ok || m.investigation != nil {
		return nil
	}
	timeout := investigationTimeout
	if c, ok := m.diagnostics.(*nativeInvestigationClient); ok && c.timeout > 0 {
		timeout = c.timeout
	}
	ctx, cancel := context.WithTimeout(m.ctx, timeout)
	v := &investigationView{
		selection: selection, binding: binding, ctx: ctx, cancel: cancel, started: m.now(),
	}
	m.investigation, m.screen, m.scroll = v, investigationScreen, 0
	if preparer, ok := m.diagnostics.(investigationPreparer); ok {
		v.preparing = true
		return func() tea.Msg {
			prepared, err := preparer.prepare(ctx, selection, binding)
			return investigationPrepared{view: v, binding: prepared, err: err}
		}
	}
	return runInvestigation(m.diagnostics, v)
}

func (m *Model) completeInvestigationPreparation(reply investigationPrepared) tea.Cmd {
	v := m.investigation
	if v == nil || v != reply.view || !v.preparing || v.ctx.Err() != nil {
		return nil
	}
	selection, binding, ok := m.boundInvestigation()
	if !ok || selection != v.selection || binding.target != v.binding.target {
		m.closeInvestigation()
		return nil
	}
	if reply.err != nil || reply.binding != binding {
		v.message = "Diagnostics sign-in could not be completed. Press Esc and try again."
		v.cancel()
		return nil
	}
	v.binding, v.preparing = binding, false
	return runInvestigation(m.diagnostics, v)
}

func runInvestigation(client investigationClient, v *investigationView) tea.Cmd {
	ctx, selection, binding := v.ctx, v.selection, v.binding
	return func() tea.Msg {
		if err := ctx.Err(); err != nil {
			return investigationReply{view: v, err: err}
		}
		response, err := client.investigate(ctx, selection, binding)
		return investigationReply{view: v, response: response, err: err}
	}
}

func (m *Model) closeInvestigation() {
	if v := m.investigation; v != nil {
		v.cancel()
		m.investigation, m.screen, m.scroll = nil, dashboard, 0
	}
}

// Recheck before processing any message, including publishing a report or
// retaining one on screen when the selection or identity changes.
func (m *Model) checkInvestigation() {
	v := m.investigation
	if v == nil {
		return
	}
	if c, ok := m.diagnostics.(*nativeInvestigationClient); ok && c.sessionEnded() {
		v.cancel()
		v.report = investigationReport{}
		v.message = errNativeSessionEnded.Error()
		return
	}
	selection, binding, ok := m.boundInvestigation()
	if !ok || selection != v.selection || binding.target != v.binding.target || (!v.preparing && binding != v.binding) {
		m.closeInvestigation()
		return
	}
	if v.message == "" && v.report.InvocationID == "" && v.ctx.Err() != nil {
		v.message = "Investigation deadline elapsed."
		if v.preparing {
			v.message = "Diagnostics sign-in deadline elapsed. Press Esc and try again."
		}
	}
}

func (m *Model) applyInvestigation(reply investigationReply) {
	v := m.investigation
	if v == nil || v != reply.view || v.preparing || v.ctx.Err() != nil || v.report.InvocationID != "" || v.message != "" {
		return
	}
	defer v.cancel()
	if reply.err != nil {
		v.message = "The diagnostics endpoint could not complete this investigation."
		return
	}
	report, err := acceptInvestigation(reply.response, v.binding.target, v.started, m.now())
	if err != nil {
		v.message = err.Error()
		return
	}
	v.report = report
}

func (m *Model) investigationKey(key string) tea.Cmd {
	switch key {
	case "esc":
		m.closeInvestigation()
	case "q":
		m.closeInvestigation()
		return tea.Quit
	case "up", "k":
		m.scroll = max(0, m.scroll-1)
	case "down", "j", "pgdown", "end":
		last := max(0, len(m.panelLines())-m.panelHeight())
		switch key {
		case "pgdown":
			m.scroll = min(m.scroll+m.panelHeight(), last)
		case "end":
			m.scroll = last
		default:
			m.scroll = min(m.scroll+1, last)
		}
	case "pgup":
		m.scroll = max(0, m.scroll-m.panelHeight())
	case "home":
		m.scroll = 0
	}
	return nil
}

func (m *Model) investigationLines() []string {
	v := m.investigation
	if v == nil {
		return nil
	}
	target, report := v.binding.target, v.report
	lines := []string{"Workload investigation", safe(target.Cluster + " / " + target.Namespace + " / " + target.Workload), ""}
	switch {
	case v.message != "":
		return append(lines, v.message)
	case report.InvocationID == "":
		return append(lines, "Investigation in progress…")
	}

	summary := report.Summary
	if detail, abstained := strings.CutPrefix(summary, abstentionPrefix); abstained {
		lines = append(lines, "Abstained")
		summary = strings.TrimSpace(detail)
	}
	lines = append(lines, safe(summary), "", "Invocation  "+safe(report.InvocationID))
	for _, cause := range report.Causes {
		lines = append(lines, "", safe(cause.Hypothesis)+" ("+cause.Confidence+" confidence)",
			"Supporting evidence  "+safe(strings.Join(cause.Supporting, ", ")))
		if len(cause.Contradicting) != 0 {
			lines = append(lines, "Counter-evidence  "+safe(strings.Join(cause.Contradicting, ", ")))
		} else if cause.CounterStatus == "none_found" {
			lines = append(lines, "Counter-evidence checked. None found.")
		}
	}
	if len(report.Evidence) != 0 {
		lines = append(lines, "", "Evidence references")
	}
	for _, item := range report.Evidence {
		lines = append(lines, safe(fmt.Sprintf("%s  %s  %s  %s  %s", item.ID, item.Type, item.Source,
			item.Status, item.CollectedAt.UTC().Format(time.RFC3339))))
		if item.Reason != "" {
			lines = append(lines, safe(item.Reason))
		}
	}
	return lines
}
