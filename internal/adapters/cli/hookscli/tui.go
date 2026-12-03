package hookscli

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"

	"hypercompact/internal/adapters/installer"
)

const (
	ansiReset  = "\033[0m"
	ansiBold   = "\033[1m"
	ansiDim    = "\033[90m"
	ansiMint   = "\033[38;5;48m"
	ansiMintB  = "\033[1;38;5;48m"
	ansiCyan   = "\033[36m"
	ansiYellow = "\033[33m"
	ansiWhiteB = "\033[1;37m"
	ansiHide   = "\033[?25l"
	ansiShow   = "\033[?25h"
	ansiClear  = "\033[2J\033[H"
)

type tuiAgentOption struct {
	status   installer.AgentStatus
	label    string
	selected bool
}

type installTUIModel struct {
	agents       []tuiAgentOption
	installSkill bool
	mode         string
	scope        string
	dir          string
	cursor       int
	warning      string
	cancelled    bool
	confirmed    bool
}

func agentDisplayName(agent string) string {
	switch agent {
	case "claude":
		return "Claude Code"
	case "codex":
		return "Codex CLI"
	case "agy":
		return "Antigravity"
	default:
		return agent
	}
}

func newInstallTUIModel(statuses []installer.AgentStatus, scope, dir, mode string) *installTUIModel {
	if mode != "observe" {
		mode = "compact"
	}
	if scope != "project" {
		scope = "user"
	}
	opts := make([]tuiAgentOption, 0, len(statuses))
	for _, st := range statuses {
		opts = append(opts, tuiAgentOption{
			status:   st,
			label:    agentDisplayName(st.Agent),
			selected: st.BinaryFound,
		})
	}
	m := &installTUIModel{
		agents:       opts,
		installSkill: true,
		mode:         mode,
		scope:        scope,
		dir:          dir,
	}
	m.cursor = m.firstSelectableIndex()
	return m
}

func (m *installTUIModel) rowCount() int {
	// agents + skill + mode + scope
	return len(m.agents) + 3
}

func (m *installTUIModel) isSelectable(idx int) bool {
	if idx < 0 || idx >= m.rowCount() {
		return false
	}
	if idx < len(m.agents) {
		return m.agents[idx].status.BinaryFound
	}
	return true
}

func (m *installTUIModel) firstSelectableIndex() int {
	for i := 0; i < m.rowCount(); i++ {
		if m.isSelectable(i) {
			return i
		}
	}
	return len(m.agents)
}

func (m *installTUIModel) move(delta int) {
	n := m.rowCount()
	if n == 0 {
		return
	}
	pos := m.cursor
	for step := 0; step < n; step++ {
		pos = (pos + delta + n) % n
		if m.isSelectable(pos) {
			m.cursor = pos
			m.warning = ""
			return
		}
	}
}

func (m *installTUIModel) toggleCurrent() {
	m.warning = ""
	if m.cursor < len(m.agents) {
		if m.agents[m.cursor].status.BinaryFound {
			m.agents[m.cursor].selected = !m.agents[m.cursor].selected
		}
		return
	}
	switch m.cursor - len(m.agents) {
	case 0:
		m.installSkill = !m.installSkill
	case 1:
		if m.mode == "compact" {
			m.mode = "observe"
		} else {
			m.mode = "compact"
		}
	case 2:
		if m.scope == "user" {
			m.scope = "project"
		} else {
			m.scope = "user"
		}
	}
}

func (m *installTUIModel) toggleAllAgents() {
	m.warning = ""
	anyUnselected := false
	for _, a := range m.agents {
		if a.status.BinaryFound && !a.selected {
			anyUnselected = true
			break
		}
	}
	for i := range m.agents {
		if m.agents[i].status.BinaryFound {
			m.agents[i].selected = anyUnselected
		}
	}
}

func (m *installTUIModel) selectedAgents() []string {
	var out []string
	for _, a := range m.agents {
		if a.status.BinaryFound && a.selected {
			out = append(out, a.status.Agent)
		}
	}
	return out
}

func (m *installTUIModel) hasAvailableAgent() bool {
	for _, a := range m.agents {
		if a.status.BinaryFound {
			return true
		}
	}
	return false
}

// handleKey processes a single key token and returns true when the TUI should exit.
func (m *installTUIModel) handleKey(key string) bool {
	switch key {
	case "up", "k":
		m.move(-1)
	case "down", "j":
		m.move(1)
	case " ":
		m.toggleCurrent()
	case "a":
		m.toggleAllAgents()
	case "enter":
		if !m.hasAvailableAgent() {
			m.cancelled = true
			return true
		}
		if len(m.selectedAgents()) == 0 {
			m.warning = "Select at least one installed agent (or press q to cancel)."
			return false
		}
		m.confirmed = true
		return true
	case "q", "esc", "ctrl+c":
		m.cancelled = true
		return true
	}
	return false
}

func visibleLen(s string) int {
	n := 0
	inEsc := false
	for _, r := range s {
		if inEsc {
			if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
				inEsc = false
			}
			continue
		}
		if r == '\033' {
			inEsc = true
			continue
		}
		n++
	}
	return n
}

func boxLine(content string, width int) string {
	pad := width - visibleLen(content)
	if pad < 0 {
		pad = 0
	}
	return ansiDim + "│" + ansiReset + " " + content + strings.Repeat(" ", pad) + " " + ansiDim + "│" + ansiReset
}

func (m *installTUIModel) render() string {
	const innerWidth = 64
	var b strings.Builder

	top := ansiDim + "╭" + strings.Repeat("─", innerWidth+2) + "╮" + ansiReset
	sep := ansiDim + "├" + strings.Repeat("─", innerWidth+2) + "┤" + ansiReset
	bot := ansiDim + "╰" + strings.Repeat("─", innerWidth+2) + "╯" + ansiReset

	b.WriteString(top + "\n")
	header := ansiMintB + "◆ hypercompact" + ansiReset
	b.WriteString(boxLine(header, innerWidth) + "\n")
	b.WriteString(sep + "\n")

	b.WriteString(boxLine(ansiWhiteB+"Agents"+ansiReset, innerWidth) + "\n")
	for i, a := range m.agents {
		pointer := "  "
		if i == m.cursor {
			pointer = ansiMintB + "▸ " + ansiReset
		}
		if !a.status.BinaryFound {
			line := fmt.Sprintf("%s%s[—] %-12s (%s not in PATH)%s", pointer, ansiDim, a.label, a.status.Agent, ansiReset)
			b.WriteString(boxLine(line, innerWidth) + "\n")
			continue
		}
		box := ansiDim + "[ ]" + ansiReset
		if a.selected {
			box = ansiMintB + "[x]" + ansiReset
		}
		meta := a.status.Version
		if meta == "" {
			meta = a.status.Agent + " found"
		}
		if len(meta) > 22 {
			meta = meta[:22]
		}
		badge := ""
		if a.status.Installed {
			badge = " " + ansiCyan + "· active (" + a.status.Mode + ")" + ansiReset
		}
		line := fmt.Sprintf("%s%s %s%-12s%s %s(%s)%s%s", pointer, box, ansiWhiteB, a.label, ansiReset, ansiDim, meta, ansiReset, badge)
		b.WriteString(boxLine(line, innerWidth) + "\n")
	}

	b.WriteString(boxLine("", innerWidth) + "\n")

	// Skill row
	skillIdx := len(m.agents)
	skillPtr := "  "
	if m.cursor == skillIdx {
		skillPtr = ansiMintB + "▸ " + ansiReset
	}
	skillBox := ansiDim + "[ ]" + ansiReset
	if m.installSkill {
		skillBox = ansiMintB + "[x]" + ansiReset
	}
	b.WriteString(boxLine(fmt.Sprintf("%s%s %sSkill%s %s(SKILL.md)%s", skillPtr, skillBox, ansiWhiteB, ansiReset, ansiDim, ansiReset), innerWidth) + "\n")

	// Mode row
	modeIdx := len(m.agents) + 1
	modePtr := "  "
	if m.cursor == modeIdx {
		modePtr = ansiMintB + "▸ " + ansiReset
	}
	b.WriteString(boxLine(fmt.Sprintf("%s%sMode:%s  %s%s%s", modePtr, ansiWhiteB, ansiReset, ansiMintB, m.mode, ansiReset), innerWidth) + "\n")

	// Scope row
	scopeIdx := len(m.agents) + 2
	scopePtr := "  "
	if m.cursor == scopeIdx {
		scopePtr = ansiMintB + "▸ " + ansiReset
	}
	b.WriteString(boxLine(fmt.Sprintf("%s%sScope:%s %s%s%s", scopePtr, ansiWhiteB, ansiReset, ansiMintB, m.scope, ansiReset), innerWidth) + "\n")

	if !m.hasAvailableAgent() {
			m.cancelled = true
			return true
		}
		if len(m.selectedAgents()) == 0 {
			m.warning = "Select at least one installed agent (or press q to cancel)."
			return false
		}
		m.confirmed = true
		return true
	case "q", "esc", "ctrl+c":
		m.cancelled = true
		return true
	}
	return false
}

func visibleLen(s string) int {
	n := 0
	inEsc := false
	for _, r := range s {
		if inEsc {
			if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
				inEsc = false
			}
			continue
		}
		if r == '\033' {
			inEsc = true
			continue
		}
		n++
	}
	return n
}

func boxLine(content string, width int) string {
	pad := width - visibleLen(content)
	if pad < 0 {
		pad = 0
	}
	return ansiDim + "│" + ansiReset + " " + content + strings.Repeat(" ", pad) + " " + ansiDim + "│" + ansiReset
}

func (m *installTUIModel) render() string {
	const innerWidth = 64
	var b strings.Builder

	top := ansiDim + "╭" + strings.Repeat("─", innerWidth+2) + "╮" + ansiReset
	sep := ansiDim + "├" + strings.Repeat("─", innerWidth+2) + "┤" + ansiReset
	bot := ansiDim + "╰" + strings.Repeat("─", innerWidth+2) + "╯" + ansiReset

	b.WriteString(top + "\n")
	header := ansiMintB + "◆ hypercompact" + ansiReset
	b.WriteString(boxLine(header, innerWidth) + "\n")
	b.WriteString(sep + "\n")

	b.WriteString(boxLine(ansiWhiteB+"Agents"+ansiReset, innerWidth) + "\n")
	for i, a := range m.agents {
		pointer := "  "
		if i == m.cursor {
			pointer = ansiMintB + "▸ " + ansiReset
		}
		if !a.status.BinaryFound {
			line := fmt.Sprintf("%s%s[—] %-12s (%s not in PATH)%s", pointer, ansiDim, a.label, a.status.Agent, ansiReset)
			b.WriteString(boxLine(line, innerWidth) + "\n")
			continue
		}
		box := ansiDim + "[ ]" + ansiReset
		if a.selected {
			box = ansiMintB + "[x]" + ansiReset
		}
		meta := a.status.Version
		if meta == "" {
			meta = a.status.Agent + " found"
		}
		if len(meta) > 22 {
			meta = meta[:22]
		}
		badge := ""
		if a.status.Installed {
			badge = " " + ansiCyan + "· active (" + a.status.Mode + ")" + ansiReset
		}
		line := fmt.Sprintf("%s%s %s%-12s%s %s(%s)%s%s", pointer, box, ansiWhiteB, a.label, ansiReset, ansiDim, meta, ansiReset, badge)
		b.WriteString(boxLine(line, innerWidth) + "\n")
	}

	b.WriteString(boxLine("", innerWidth) + "\n")

	// Skill row
	skillIdx := len(m.agents)
	skillPtr := "  "
	if m.cursor == skillIdx {
		skillPtr = ansiMintB + "▸ " + ansiReset
	}
	skillBox := ansiDim + "[ ]" + ansiReset
	if m.installSkill {
		skillBox = ansiMintB + "[x]" + ansiReset
	}
	b.WriteString(boxLine(fmt.Sprintf("%s%s %sSkill%s %s(SKILL.md)%s", skillPtr, skillBox, ansiWhiteB, ansiReset, ansiDim, ansiReset), innerWidth) + "\n")

	// Mode row
	modeIdx := len(m.agents) + 1
	modePtr := "  "
	if m.cursor == modeIdx {
		modePtr = ansiMintB + "▸ " + ansiReset
	}
	b.WriteString(boxLine(fmt.Sprintf("%s%sMode:%s  %s%s%s", modePtr, ansiWhiteB, ansiReset, ansiMintB, m.mode, ansiReset), innerWidth) + "\n")

	// Scope row
	scopeIdx := len(m.agents) + 2
	scopePtr := "  "
	if m.cursor == scopeIdx {
		scopePtr = ansiMintB + "▸ " + ansiReset
	}
	b.WriteString(boxLine(fmt.Sprintf("%s%sScope:%s %s%s%s", scopePtr, ansiWhiteB, ansiReset, ansiMintB, m.scope, ansiReset), innerWidth) + "\n")

	// MCP always-on row
	mcpLine := fmt.Sprintf("  %s[✓]%s %sMCP server%s %s· always on%s", ansiMint, ansiReset, ansiWhiteB, ansiReset, ansiDim, ansiReset)
	b.WriteString(boxLine(mcpLine, innerWidth) + "\n")

	if !m.hasAvailableAgent() {
		b.WriteString(boxLine("", innerWidth) + "\n")
		b.WriteString(boxLine(ansiYellow+"No supported CLIs (claude, codex, agy) found in PATH."+ansiReset, innerWidth) + "\n")
	} else if m.warning != "" {
		b.WriteString(boxLine("", innerWidth) + "\n")
		b.WriteString(boxLine(ansiYellow+m.warning+ansiReset, innerWidth) + "\n")
	}

	b.WriteString(sep + "\n")
	footer := ansiDim + "↑↓ move · space toggle · a all · enter install · q quit" + ansiReset
	b.WriteString(boxLine(footer, innerWidth) + "\n")
	b.WriteString(bot + "\n")
	return b.String()
}

func isTerminal(f *os.File) bool {
	if f == nil {
		return false
	}
	info, err := f.Stat()
	if err != nil {
		return false
	}
	return (info.Mode() & os.ModeCharDevice) != 0
}

func readKey(in io.Reader) (string, error) {
	var buf [3]byte
	n, err := in.Read(buf[:1])
	if err != nil || n == 0 {
		return "", err
	}
	switch buf[0] {
	case 3:
		return "ctrl+c", nil
	case '\r', '\n':
		return "enter", nil
	case ' ':
		return " ", nil
	case 'q', 'Q':
		return "q", nil
	case 'j', 'J':
		return "j", nil
	case 'k', 'K':
		return "k", nil
	case 'a', 'A':
		return "a", nil
	case 27:
		// Read potential CSI sequence bytes if available.
		n2, err2 := in.Read(buf[1:2])
		if err2 != nil || n2 == 0 {
			return "esc", nil
		}
		if buf[1] == '[' {
			n3, err3 := in.Read(buf[2:3])
			if err3 == nil && n3 == 1 {
				switch buf[2] {
				case 'A':
					return "up", nil
				case 'B':
					return "down", nil
				}
			}
		}
		return "esc", nil
	default:
		return "", nil
	}
}

func runInstallTUI(scope, dir, mode string, out io.Writer) error {
	statuses, err := installer.InspectStatus(scope, dir)
	if err != nil {
		return err
	}
	m := newInstallTUIModel(statuses, scope, dir, mode)

	savedState, err := sttySave()
	if err != nil {
		return fmt.Errorf("interactive terminal required (stty: %w); pass a target like 'hypercomp install all'", err)
	}
	if err := sttyRaw(); err != nil {
		return fmt.Errorf("enable raw terminal mode: %w", err)
	}
	restore := func() {
		_ = sttyRestore(savedState)
		_, _ = io.WriteString(out, ansiShow)
	}
	defer restore()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigCh)
	go func() {
		if _, ok := <-sigCh; ok {
			restore()
			os.Exit(130)
		}
	}()

	_, _ = io.WriteString(out, ansiHide)
	for {
		_, _ = io.WriteString(out, ansiClear+m.render())
		key, err := readKey(os.Stdin)
		if err != nil {
			return err
		}
		if m.handleKey(key) {
			break
		}
	}

	restore()
	_, _ = io.WriteString(out, "\n")

	if m.cancelled {
		fmt.Fprintln(out, "Installation cancelled.")
		return nil
	}

	selfBin, err := os.Executable()
	if err != nil {
		return err
	}

	selected := m.selectedAgents()
	for _, agent := range selected {
		hookPath, err := installer.Install(agent, m.scope, m.dir, m.mode, selfBin)
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "%s✓%s %s hooks + MCP installed (%s, mode=%s): %s\n", ansiMintB, ansiReset, agentDisplayName(agent), m.scope, m.mode, hookPath)
		if m.installSkill {
			skillPath, err := installer.InstallSkill(agent, m.scope, m.dir)
			if err != nil {
				return err
			}
			fmt.Fprintf(out, "%s✓%s %s skill installed: %s\n", ansiMintB, ansiReset, agentDisplayName(agent), skillPath)
		}
	}
	return nil
}

func sttySave() (string, error) {
	var out bytes.Buffer
	cmd := exec.Command("stty", "-g")
	cmd.Stdin = os.Stdin
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return "", err
	}
	return strings.TrimSpace(out.String()), nil
}

func sttyRaw() error {
	cmd := exec.Command("stty", "-icanon", "-echo", "min", "1", "time", "0")
	cmd.Stdin = os.Stdin
	return cmd.Run()
}

func sttyRestore(state string) error {
	if state == "" {
		return nil
	}
	cmd := exec.Command("stty", state)
	cmd.Stdin = os.Stdin
	return cmd.Run()
}
