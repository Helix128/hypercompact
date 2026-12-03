package hookscli

import (
	"slices"
	"strings"
	"testing"

	"hypercompact/internal/adapters/installer"
)

func TestInstallTUIModelSelectionAndNavigation(t *testing.T) {
	statuses := []installer.AgentStatus{
		{Agent: "claude", BinaryFound: true, Version: "2.1.0", Installed: true, Mode: "compact"},
		{Agent: "codex", BinaryFound: false},
		{Agent: "agy", BinaryFound: true, Version: "1.4.2"},
	}
	m := newInstallTUIModel(statuses, "user", ".", "compact")

	// Only installed binaries should be pre-selected.
	if got := m.selectedAgents(); !slices.Equal(got, []string{"claude", "agy"}) {
		t.Fatalf("initial selectedAgents = %v, want [claude agy]", got)
	}
	if !m.installSkill {
		t.Fatal("expected installSkill default true")
	}
	if m.cursor != 0 {
		t.Fatalf("expected initial cursor at 0 (claude), got %d", m.cursor)
	}

	// Moving down from claude (0) should skip unavailable codex (1) and land on agy (2).
	m.handleKey("down")
	if m.cursor != 2 {
		t.Fatalf("expected cursor to skip unavailable codex and land on 2, got %d", m.cursor)
	}

	// Space toggles agy off.
	m.handleKey(" ")
	if got := m.selectedAgents(); !slices.Equal(got, []string{"claude"}) {
		t.Fatalf("selectedAgents after toggling agy = %v, want [claude]", got)
	}

	// Move to skill (3), mode (4), scope (5) and toggle each.
	m.handleKey("j")
	if m.cursor != 3 {
		t.Fatalf("expected cursor at 3 (skill), got %d", m.cursor)
	}
	m.handleKey(" ")
	if m.installSkill {
		t.Fatal("expected installSkill false after toggle")
	}

	m.handleKey("j")
	m.handleKey(" ")
	if m.mode != "observe" {
		t.Fatalf("expected mode observe after toggle, got %s", m.mode)
	}

	m.handleKey("j")
	m.handleKey(" ")
	if m.scope != "project" {
		t.Fatalf("expected scope project after toggle, got %s", m.scope)
	}

	// Confirming with claude selected succeeds.
	if done := m.handleKey("enter"); !done || !m.confirmed || m.cancelled {
		t.Fatalf("expected enter to confirm, got done=%v confirmed=%v cancelled=%v", done, m.confirmed, m.cancelled)
	}
}

func TestInstallTUIModelRequiresAgentOrCancel(t *testing.T) {
	statuses := []installer.AgentStatus{
		{Agent: "claude", BinaryFound: true},
		{Agent: "codex", BinaryFound: false},
	}
	m := newInstallTUIModel(statuses, "user", ".", "compact")
	m.handleKey(" ") // deselect claude

	if done := m.handleKey("enter"); done {
		t.Fatal("expected enter with 0 selected agents not to exit")
	}
	if m.warning == "" {
		t.Fatal("expected warning when 0 agents selected")
	}

	if done := m.handleKey("q"); !done || !m.cancelled {
		t.Fatal("expected q to cancel")
	}
}

func TestInstallTUIModelRenderIncludesRequiredSections(t *testing.T) {
	statuses := []installer.AgentStatus{
		{Agent: "claude", BinaryFound: true, Version: "2.1.0"},
		{Agent: "codex", BinaryFound: false},
	}
	m := newInstallTUIModel(statuses, "user", ".", "compact")
	rendered := m.render()
	for _, want := range []string{
		"Hypercompact",
		"Claude Code",
		"codex not in PATH",
		"Install Hypercompact skill",
		"MCP server (hypercompact-skills)",
		"always included",
	} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("rendered TUI missing %q:\n%s", want, rendered)
		}
	}
}
