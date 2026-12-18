package tui

import (
	"context"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/openkubes/ok-fleet/internal/kube"
)

const logBufferLines = 1024

type logRun struct {
	cancel context.CancelFunc
	lines  chan string
	done   chan error
}

type logBatch struct {
	run      *logRun
	lines    []string
	finished bool
	err      error
}

func readLogBatch(run *logRun) tea.Cmd {
	return func() tea.Msg {
		var batch logBatch
		batch.run = run
		for range 128 {
			var line string
			var ok bool
			if len(batch.lines) == 0 {
				line, ok = <-run.lines
			} else {
				select {
				case line, ok = <-run.lines:
				default:
					return batch
				}
			}
			if !ok {
				batch.finished, batch.err = true, <-run.done
				return batch
			}
			batch.lines = append(batch.lines, line)
		}
		return batch
	}
}

func (m *Model) startLog() tea.Cmd {
	o := m.operation
	if o.object.State != kube.Responded || len(o.object.Object.Containers) == 0 {
		return nil
	}
	o.stopLog()
	o.lines, o.offset, o.paused, o.message = nil, 0, false, "Opening log stream"
	ctx, cancel := context.WithCancel(o.ctx)
	run := &logRun{cancel: cancel, lines: make(chan string, 128), done: make(chan error, 1)}
	o.log = run
	options := o.logOptions
	options.Container = o.object.Object.Containers[o.index].Name
	session, key := o.session, o.key
	m.logWorkers.Go(func() {
		run.done <- session.Logs(ctx, key, options, func(s string) bool {
			select {
			case run.lines <- safe(s):
				return true
			case <-ctx.Done():
				return false
			}
		})
		close(run.lines)
	})
	return readLogBatch(run)
}

func (o *operation) stopLog() {
	if o.log != nil {
		o.log.cancel()
		o.log = nil
	}
}

func (m *Model) applyLog(batch logBatch) tea.Cmd {
	o := m.operation
	if o == nil || o.log != batch.run {
		return nil
	}
	if o.paused {
		needle := strings.ToLower(o.filter.Value())
		for _, line := range batch.lines {
			if matchesText(needle, line) {
				o.offset++
			}
		}
		o.offset = min(logBufferLines, o.offset)
	}
	o.lines = append(o.lines, batch.lines...)
	if extra := len(o.lines) - logBufferLines; extra > 0 {
		copy(o.lines, o.lines[extra:])
		clear(o.lines[logBufferLines:])
		o.lines = o.lines[:logBufferLines]
	}
	o.message = "Receiving logs"
	if batch.finished {
		o.stopLog()
		o.message = "Log stream ended"
		if batch.err != nil {
			o.message = batch.err.Error()
		}
		return nil
	}
	return readLogBatch(batch.run)
}

func (m *Model) logKey(k string) tea.Cmd {
	o := m.operation
	switch k {
	case "enter", "r":
		return m.startLog()
	case "[", "]":
		delta := 1
		if k == "[" {
			delta = -1
		}
		o.index = min(max(0, o.index+delta), max(0, len(o.object.Object.Containers)-1))
	case "v":
		o.logOptions.Previous = !o.logOptions.Previous
		if o.logOptions.Previous {
			o.logOptions.Follow = false
		}
	case "f":
		o.logOptions.Follow = !o.logOptions.Follow
		if o.logOptions.Follow {
			o.logOptions.Previous = false
		}
	case "t":
		o.logOptions.Timestamps = !o.logOptions.Timestamps
	case "p":
		o.paused = !o.paused
		if !o.paused {
			o.offset = 0
		}
		return nil
	case "up", "pgup", "home":
		o.paused = true
		distance := 1
		if k == "pgup" {
			distance = max(1, m.panelHeight()-4)
		}
		if k == "home" {
			distance = logBufferLines
		}
		o.offset = min(logBufferLines, o.offset+distance)
		return nil
	case "down", "pgdown", "end":
		distance := 1
		if k == "pgdown" {
			distance = max(1, m.panelHeight()-4)
		}
		if k == "end" {
			distance = logBufferLines
		}
		o.offset = max(0, o.offset-distance)
		return nil
	default:
		return nil
	}
	o.stopLog()
	o.lines, o.message, o.offset, o.paused = nil, "", 0, false
	return nil
}

func (m *Model) logLines(scope string) []string {
	o := m.operation
	out := []string{scope}
	if o.objectBusy {
		return append(out, "Loading Pod containers…")
	}
	if o.objectError != "" {
		return append(out, safe(o.objectError))
	}
	if o.object.State != kube.Responded {
		return append(out, safe(string(o.object.State)))
	}
	containers := o.object.Object.Containers
	if len(containers) == 0 {
		return append(out, "No containers reported")
	}
	c := containers[o.index]
	out = append(out, fmt.Sprintf("Container  %s  [%d/%d] · tail %d", safe(c.Name), o.index+1, len(containers), o.logOptions.Tail),
		fmt.Sprintf("Follow %t  ·  Previous %t  ·  Timestamps %t", o.logOptions.Follow, o.logOptions.Previous, o.logOptions.Timestamps))
	if o.filter.Focused() || o.filter.Value() != "" {
		out = append(out, o.filter.View())
	}
	status := o.message
	if status == "" {
		status = "Enter starts the log stream"
	}
	if o.paused {
		status += "  ·  Scroll paused"
	}
	out = append(out, safe(status))
	filter := strings.ToLower(o.filter.Value())
	var lines []string
	for _, line := range o.lines {
		if matchesText(filter, line) {
			lines = append(lines, line)
		}
	}
	count := max(1, m.panelHeight()-len(out))
	end := len(lines) - min(o.offset, max(0, len(lines)-count))
	return append(out, lines[max(0, end-count):end]...)
}
