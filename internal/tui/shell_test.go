package tui

import (
	"errors"
	"os/exec"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/openkubes/ok-fleet/internal/app"
	"github.com/openkubes/ok-fleet/internal/fleet"
	"github.com/openkubes/ok-fleet/internal/topology"
)

func TestOperatorShellConfirmsRunsAndRestoresTheView(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	m := New(t.Context(), app.New(fleet.Inputs{}), "OpenKubes OK Fleet")
	t.Cleanup(m.Close)
	m.Update(tea.WindowSizeMsg{Width: 160, Height: 40})
	m.enterLiveTopology(topology.NewFixtureSource(topology.Scenario{Name: "diag", Frames: []topology.Snapshot{diagFleet()}}))
	m.topo.diag, m.topo.table = true, true
	m.syncLive()
	m.topologyKey("down")
	sel := m.topo.sel
	var ran *exec.Cmd
	m.runShell = func(c *exec.Cmd) tea.Cmd { ran = c; return func() tea.Msg { return shellDoneMsg{} } }

	if cmd := m.key(tea.KeyPressMsg{Code: '!', Text: "!"}); cmd != nil || !m.shellConfirm {
		t.Fatal("! asks for confirmation first")
	}
	v := ansi.Strip(m.View().Content)
	for _, want := range []string{"OPERATOR SHELL", "OUTSIDE OK Fleet's read-only protection", "your own credentials", "gives the AI no access", "OK2_OPERATOR_SHELL=1", "Enter Open operator shell"} {
		if !strings.Contains(v, want) {
			t.Fatalf("confirmation missing %q\n%s", want, v)
		}
	}
	m.key(tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.shellConfirm || ran != nil {
		t.Fatal("any key other than Enter cancels without running anything")
	}
	m.key(tea.KeyPressMsg{Code: '!', Text: "!"})
	cmd := m.key(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil || ran == nil || ran.Path != "/bin/sh" || len(ran.Args) != 1 {
		t.Fatalf("Enter runs the operator's shell without arguments: %+v", ran)
	}
	extra := 0
	for _, e := range ran.Env {
		if strings.HasPrefix(e, "OK2_OPERATOR_SHELL=") {
			extra++
		}
	}
	if extra != 1 || !slices.Contains(ran.Env, "OK2_OPERATOR_SHELL=1") {
		t.Fatal("only the marker is added to the operator's environment")
	}
	m.Update(cmd())
	if m.screen != topologyScreen || m.topo == nil || !m.topo.diag || m.topo.sel != sel {
		t.Fatal("the same view and selection return after the shell")
	}
	if v := ansi.Strip(m.View().Content); !strings.Contains(v, "Back in OK Fleet (read-only)") {
		t.Fatalf("return notice\n%s", v)
	}
	m.Update(shellDoneMsg{err: errors.New("exit status 2")})
	if !strings.Contains(m.shellNote, "exit status 2") {
		t.Fatal("a shell error is reported")
	}
	m.key(tea.KeyPressMsg{Code: 'j', Text: "j"})
	if m.shellNote != "" {
		t.Fatal("the notice clears on the next key")
	}
}

func TestShellIsNotTriggeredWhileTyping(t *testing.T) {
	m := diagModel(t, nil)
	m.screen = topologyScreen
	m.key(tea.KeyPressMsg{Code: '/', Text: "/"})
	m.key(tea.KeyPressMsg{Code: '!', Text: "!"})
	if m.shellConfirm || m.topo.filter != "!" {
		t.Fatal("! is text while a filter is typed")
	}
}

func TestShellPathFallsBackSafely(t *testing.T) {
	for _, sh := range []string{"", "zsh", "/nonexistent/shell", "/etc/hosts"} {
		t.Setenv("SHELL", sh)
		if shellPath() != "/bin/sh" {
			t.Fatalf("SHELL=%q must fall back to /bin/sh", sh)
		}
	}
}

func TestShellPaletteCommand(t *testing.T) {
	m := New(t.Context(), app.New(fleet.Inputs{}), "OpenKubes OK Fleet")
	t.Cleanup(m.Close)
	m.Update(tea.WindowSizeMsg{Width: 160, Height: 40})
	view := runCommand(t, m, ":shell")
	if !m.shellConfirm || !strings.Contains(view, "OPERATOR SHELL") {
		t.Fatalf(":shell opens the confirmation\n%s", view)
	}
	m.key(tea.KeyPressMsg{Code: tea.KeyEscape})
	m.Update(key(':'))
	if l := ansi.Strip(strings.Join(m.paletteLines(), "\n")); !strings.Contains(l, "also ! from any view") {
		t.Fatalf("the palette names the ! shortcut\n%s", l)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	m.Update(key('?'))
	if v := ansi.Strip(m.View().Content); !strings.Contains(v, "Operator shell") {
		t.Fatalf("help names the operator shell\n%s", v)
	}
}
