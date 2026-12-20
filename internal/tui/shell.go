package tui

import (
	"os"
	"os/exec"
	"path/filepath"

	tea "charm.land/bubbletea/v2"
)

// The operator shell suspends the TUI, runs the operator's own interactive
// shell in this terminal and restores the same view on exit. It is a local
// operator session OUTSIDE OK Fleet's read-only boundary: commands typed there
// run with the operator's own credentials. Only the operator can open it (a
// keystroke plus a confirmation); the observation engine, diagnostics and AI
// have no path to it, and nothing is typed, injected or executed in it by ok2.

type shellDoneMsg struct{ err error }

// shellPath is $SHELL when it is an absolute path to an executable file,
// otherwise /bin/sh.
func shellPath() string {
	if sh := os.Getenv("SHELL"); filepath.IsAbs(sh) {
		if info, err := os.Stat(sh); err == nil && info.Mode().IsRegular() && info.Mode()&0o111 != 0 {
			return sh
		}
	}
	return "/bin/sh"
}

// operatorShell is the command run: the shell without arguments, the
// operator's own environment plus a marker a prompt can show. No credentials
// or commands are added.
func operatorShell() *exec.Cmd {
	c := exec.Command(shellPath())
	c.Env = append(os.Environ(), "OK2_OPERATOR_SHELL=1")
	return c
}

func (m *Model) openShellConfirm() tea.Cmd {
	m.shellConfirm, m.shellNote = true, ""
	return nil
}

// shellKey handles the confirmation: Enter opens the shell, anything else
// cancels. The current screen and view state are kept for the return.
func (m *Model) shellKey(k string) tea.Cmd {
	m.shellConfirm = false
	if k != "enter" {
		return nil
	}
	run := m.runShell
	if run == nil {
		run = func(c *exec.Cmd) tea.Cmd {
			return tea.ExecProcess(c, func(err error) tea.Msg { return shellDoneMsg{err: err} })
		}
	}
	return run(operatorShell())
}

func (m *Model) applyShellDone(msg shellDoneMsg) {
	m.shellNote = "Back in OK Fleet (read-only). The operator shell has ended."
	if msg.err != nil {
		m.shellNote = "Back in OK Fleet (read-only). The operator shell ended: " + safe(msg.err.Error())
	}
	if m.screen == topologyScreen && m.topo != nil && m.topo.isLive {
		m.syncLive()
	}
}

func (m *Model) shellConfirmLines() []string {
	return []string{
		m.accent("OPERATOR SHELL"), "",
		"Open your local shell (" + shellPath() + ") in this terminal?", "",
		"This is a local operator session OUTSIDE OK Fleet's read-only protection.",
		"Commands you run there act with your own credentials and are not checked by OK Fleet.",
		"OK Fleet types nothing into it, runs nothing in it and gives the AI no access to it.",
		"The shell sees OK2_OPERATOR_SHELL=1. Exit the shell to return to this exact view.", "",
		m.muted("Enter open shell    any other key cancel"),
	}
}
