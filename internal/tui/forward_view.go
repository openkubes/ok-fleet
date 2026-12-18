package tui

import (
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/openkubes/ok-fleet/internal/forwarding"
	"github.com/openkubes/ok-fleet/internal/kube"
	"github.com/openkubes/ok-fleet/internal/resource"
)

type forwardOptionsReply struct {
	owner   *operation
	options kube.ForwardOptions
	err     error
}

func (m *Model) openForwardForm() tea.Cmd {
	o := m.operation
	o.busy = true
	o.local, o.remote = textinput.New(), textinput.New()
	o.local.Prompt, o.remote.Prompt = "Local port  ", "Pod port  "
	o.local.Placeholder, o.remote.Placeholder = "0 · automatic", "1–65535"
	o.local.CharLimit, o.remote.CharLimit = 5, 5
	o.local.SetWidth(20)
	o.remote.SetWidth(20)
	m.styleSearch(&o.local)
	m.styleSearch(&o.remote)
	o.local.SetValue("0")
	return func() tea.Msg {
		options, err := o.session.ForwardOptions(o.ctx, o.collection.Kind, o.key)
		return forwardOptionsReply{o, options, err}
	}
}

func (m *Model) applyForwardOptions(r forwardOptionsReply) {
	o := m.operation
	if o != r.owner {
		return
	}
	o.busy, o.choices = false, r.options
	if r.err != nil {
		o.message = r.err.Error()
		return
	}
	if len(o.choices.Choices) > 0 {
		o.remote.SetValue(strconv.Itoa(int(o.choices.Choices[0].Port)))
	}
}

func (m *Model) forwardKey(msg tea.KeyPressMsg) tea.Cmd {
	o := m.operation
	if o.busy {
		return nil
	}
	k := msg.String()
	choices := o.choices.Choices
	if o.collection.Kind == resource.Services && len(choices) == 0 {
		return nil
	}
	switch k {
	case "tab", "shift+tab":
		o.confirming = false
		switch {
		case o.local.Focused() && o.collection.Kind == resource.Pods:
			o.local.Blur()
			return o.remote.Focus()
		case o.local.Focused():
			o.local.Blur()
		case o.remote.Focused():
			o.remote.Blur()
		default:
			return o.local.Focus()
		}
	case "up", "down":
		if len(choices) == 0 {
			return nil
		}
		delta := 1
		if k == "up" {
			delta = -1
		}
		o.index = min(max(0, o.index+delta), len(choices)-1)
		o.remote.SetValue(strconv.Itoa(int(choices[o.index].Port)))
		o.confirming = false
	case "enter":
		o.local.Blur()
		o.remote.Blur()
		local, localErr := strconv.ParseUint(o.local.Value(), 10, 16)
		remote, remoteErr := strconv.ParseUint(o.remote.Value(), 10, 16)
		if localErr != nil || remoteErr != nil || remote == 0 {
			o.message = "Choose a local port from 0 to 65535 and a Pod port from 1 to 65535."
			o.confirming = false
			return nil
		}
		choice := kube.ForwardChoice{Pod: o.key, Port: uint16(remote)}
		if len(choices) > 0 {
			choice = choices[o.index]
			choice.Port = uint16(remote)
			if o.collection.Kind == resource.Pods && choice.Port != choices[o.index].Port {
				choice.Name = ""
			}
		}
		if !o.confirming {
			o.confirming, o.message = true, "Press Enter to start this forward."
			return nil
		}
		id, err := o.session.StartForward(m.ctx, &m.forwards, o.collection.Kind, o.key, choice, uint16(local))
		if err != nil {
			o.message = err.Error()
			o.confirming = false
			return nil
		}
		m.beginOperation(forwardManager, false)
		for i, s := range m.forwards.Snapshot() {
			if s.ID == id {
				m.forwardSelected = i
				break
			}
		}
	default:
		if o.local.Focused() || o.remote.Focused() {
			o.confirming = false
			return m.updateOperationInput(msg)
		}
	}
	return nil
}

func (m *Model) forwardLines(scope string) []string {
	o := m.operation
	out := []string{scope}
	if len(o.cluster) != 0 && o.session != nil {
		out = append(out, "Context  "+safe(o.session.Identity().Context)+"  ·  "+safe(o.session.Identity().Source))
	}
	if o.busy {
		return append(out, "Resolving forwarding targets…")
	}
	if o.message != "" {
		out = append(out, safe(o.message))
	}
	choices := o.choices.Choices
	if len(choices) == 0 && o.collection.Kind == resource.Services {
		return out
	}
	pod := o.key.Name
	if len(choices) > 0 {
		pod = choices[o.index].Pod.Name
	}
	out = append(out, "Resolved Pod  "+safe(pod), "Listen on  127.0.0.1", o.local.View(), o.remote.View())
	if !o.confirming {
		out = append(out, "Enter reviews the selected target.")
	}
	if o.choices.Truncated {
		out = append(out, "Partial candidate inventory")
	}
	start, end := selectedRange(o.index, len(choices), max(1, m.panelHeight()-len(out)))
	for i := start; i < end; i++ {
		c := choices[i]
		mapping := fmt.Sprintf("%s:%d", safe(c.Pod.Name), c.Port)
		if c.ServicePort != 0 {
			mapping = fmt.Sprintf("Service %d → %s", c.ServicePort, mapping)
		}
		line := mapping + "  " + safe(c.Name)
		if i == o.index {
			line = m.accent("› " + line)
		} else {
			line = "  " + line
		}
		out = append(out, line)
	}
	return out
}

func (m *Model) forwardManagerKey(k string) {
	active := m.forwards.Snapshot()
	if k == "X" {
		if m.operation.confirming {
			for _, f := range active {
				m.forwards.Stop(f.ID)
			}
			m.operation.confirming = false
		} else {
			m.operation.confirming = true
		}
		return
	}
	m.operation.confirming = false
	switch k {
	case "up", "k":
		m.forwardSelected = max(0, m.forwardSelected-1)
	case "down", "j":
		m.forwardSelected = min(m.forwardSelected+1, max(0, len(active)-1))
	case "x":
		if len(active) > 0 {
			m.forwards.Stop(active[min(m.forwardSelected, len(active)-1)].ID)
		}
	}
}

func (m *Model) forwardManagerLines() []string {
	status := m.forwards.Snapshot()
	if len(status) == 0 {
		return []string{"No port forwards. Select a Pod or Service and open :forward."}
	}
	wide := m.width >= 110
	const localWidth, remoteWidth, statusWidth = 28, 24, 11
	targetWidth := m.width - localWidth - remoteWidth - statusWidth - 8
	var out []string
	if wide {
		out = append(out, m.muted(cell("CLUSTER / NAMESPACE / TARGET", targetWidth)+
			cell("LOCAL", localWidth)+cell("POD:PORT", remoteWidth)+cell("STATUS", statusWidth)+"DURATION"))
	}
	if m.operation.confirming {
		out = append(out, "Press X again to stop all forwards.")
	}
	available := m.panelHeight() - len(out)
	rowsPerTarget := 3
	if wide {
		rowsPerTarget = 2
	}
	count := max(1, available/rowsPerTarget)
	selected := min(m.forwardSelected, len(status)-1)
	start, end := selectedRange(selected, len(status), count)
	for i := start; i < end; i++ {
		f := status[i]
		now := m.now()
		if !f.Ended.IsZero() {
			now = f.Ended
		}
		duration := max(0, now.Sub(f.Started)).Truncate(time.Second).String()
		target := f.Cluster + " / " + f.Resource.Namespace + " / " + string(f.Kind) + "/" + f.Resource.Name
		local, remote := localAccess(f), net.JoinHostPort(f.Pod.Name, strconv.Itoa(int(f.Remote)))
		marker := "  "
		if i == selected {
			marker = "› "
		}
		if wide {
			label := marker + cell(target, targetWidth-2)
			if i == selected {
				label = m.accent(label)
			}
			out = append(out, label+cell(local, localWidth)+cell(remote, remoteWidth)+cell(f.State, statusWidth)+duration)
		} else {
			label := marker + safe(target)
			if i == selected {
				label = m.accent(label)
			}
			out = append(out, label, fmt.Sprintf("  %s → %s  ·  %s  ·  %s", safe(local), safe(remote), safe(f.State), duration))
		}
		if f.Reason != "" {
			out = append(out, "  "+safe(f.Reason))
		} else if i == selected {
			out = append(out, "  "+safe(f.Target.ID.Context)+"@"+safe(f.Target.ID.Source))
		}
	}
	return out
}

func localAccess(f forwarding.Status) string {
	address := net.JoinHostPort(f.Address, strconv.Itoa(int(f.Local)))
	if f.Local == 0 {
		return f.Address + ":auto"
	}
	if f.State == "Ready" {
		name := strings.ToLower(f.PortName)
		if strings.HasPrefix(name, "https") {
			return "https://" + address
		}
		if strings.HasPrefix(name, "http") {
			return "http://" + address
		}
	}
	return address
}
