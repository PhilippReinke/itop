package ui

import (
	"fmt"
	"os/exec"
	"strings"
	"time"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/philippreinke/itop/internal/containercli"
)

func (m model) Update(message tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := message.(type) {
	case tea.WindowSizeMsg:
		// A terminal handoff can report an unavailable size. Keep the last usable viewport.
		if msg.Width <= 0 || msg.Height <= 0 {
			return m, nil
		}
		m.width = msg.Width
		m.height = msg.Height
		m.move(0)
		m.panelScroll = min(m.panelScroll, m.maxPanelScroll())
		return m, nil
	case tickMsg:
		if m.panelOpen() && m.isLogs() && !m.panelLoading {
			m.panelLoading = true
			return m, tea.Batch(m.fetchPanel(), tick())
		}
		if m.mode == "" {
			return m, tea.Batch(m.load(), tick())
		}
		return m, tick()
	case listMsg:
		return m.handleList(msg), nil
	case actionMsg:
		m.handleAction(msg)
		return m, m.load()
	case panelMsg:
		m.handlePanel(msg)
		return m, nil
	case tea.KeyMsg:
		return m.handleKey(msg)
	default:
		return m, nil
	}
}

func (m model) handleList(msg listMsg) model {
	if msg.kind != m.kind() || msg.requestID != m.listRequest.Load() {
		return m
	}

	m.service = msg.service
	m.listFailed = msg.err != nil
	if msg.service == containercli.ServiceStopped {
		m.rows[msg.kind] = nil
		if !m.busy && !m.actionError {
			m.status = "Apple container service is stopped"
			m.statusError = false
		}
		return m
	}
	if msg.err != nil {
		m.rows[msg.kind] = nil
		if !m.busy && !m.actionError {
			m.status = msg.err.Error()
			m.statusError = true
		}
		return m
	}

	selected, selectionErr := m.selected()
	m.rows[msg.kind] = msg.rows
	rows := m.visible()
	if len(rows) == 0 {
		m.resetSelection()
	} else {
		if selectionErr == nil {
			for i, row := range rows {
				if row.ID == selected.ID {
					m.cursor = i
					break
				}
			}
		}
		m.move(0)
	}
	m.lastRefresh = time.Now()
	if !m.busy && !m.actionError && !m.lastRefresh.Before(m.successUntil) {
		m.status = fmt.Sprintf("%d %s", len(msg.rows), msg.kind)
		m.statusError = false
	}
	return m
}

func (m *model) handleAction(msg actionMsg) {
	m.busy = false
	if msg.err != nil {
		m.status = msg.err.Error()
		m.statusError = true
		m.actionError = true
		return
	}

	m.actionError = false
	m.status = msg.label + " complete"
	m.successUntil = time.Now().Add(4 * time.Second)
	if msg.output != "" {
		m.status += " · " + oneLine(msg.output)
	}
	m.statusError = false
}

func (m *model) handlePanel(msg panelMsg) {
	if !m.panelOpen() || msg.id != m.panelID {
		return
	}
	m.panelLoading = false
	if msg.err != nil {
		m.status = msg.err.Error()
		m.statusError = true
		return
	}
	oldMax := m.maxPanelScroll()
	followEnd := m.panelScroll >= oldMax
	m.panelBody = cleanPanelText(msg.body)
	newMax := m.maxPanelScroll()
	if m.isLogs() && followEnd {
		m.panelScroll = newMax
	} else {
		m.panelScroll = min(m.panelScroll, newMax)
	}
}

func (m model) handleKey(msg tea.KeyMsg) (model, tea.Cmd) {
	if msg.Type == tea.KeyCtrlC {
		return m, tea.Quit
	}
	switch m.mode {
	case "panel":
		return m.handlePanelKey(msg.String()), nil
	case "picker":
		return m.handlePickerKey(msg.String())
	case "confirm":
		return m.handleConfirmKey(msg.String())
	case "filter", "logFilter", "run", "pull", "create":
		return m.handleInputKey(msg)
	default:
		return m.handleNormalKey(msg.String())
	}
}

func (m model) handlePickerKey(key string) (model, tea.Cmd) {
	switch key {
	case "esc", "q":
		m.mode = ""
	case "j", "down", "tab":
		m.pickerCursor = (m.pickerCursor + 1) % len(kinds)
	case "k", "up", "shift+tab":
		m.pickerCursor = (m.pickerCursor + len(kinds) - 1) % len(kinds)
	case "enter":
		m.mode = ""
		command := m.switchView(m.pickerCursor)
		return m, command
	}
	return m, nil
}

func (m model) handlePanelKey(key string) model {
	switch key {
	case "/":
		if m.isLogs() {
			m.mode = "logFilter"
			m.input = m.logFilter
			m.logScrollBeforeInput = m.panelScroll
		}
	case "esc", "q", "enter":
		if key == "esc" && m.logFilter != "" {
			m.logFilter = ""
			m.panelScroll = m.maxPanelScroll()
			break
		}
		m.logFilter = ""
		m.mode = ""
		m.panelID++
		m.panelArgs = nil
		m.panelLoading = false
	case "j", "down":
		m.panelScroll++
	case "k", "up":
		m.panelScroll = max(0, m.panelScroll-1)
	case "pgdown":
		m.panelScroll += max(1, m.pageSize())
	case "pgup":
		m.panelScroll = max(0, m.panelScroll-max(1, m.pageSize()))
	}
	m.panelScroll = min(m.panelScroll, m.maxPanelScroll())
	return m
}

func (m model) maxPanelScroll() int {
	lines := len(m.panelLines())
	return max(0, lines-m.pageSize())
}

func (m model) handleConfirmKey(key string) (model, tea.Cmd) {
	switch key {
	case "y", "Y":
		args, label := m.pending, m.pendingLabel
		m.mode = ""
		m.pending = nil
		return m, m.beginAction(args, label, false)
	case "n", "N", "esc":
		m.mode = ""
		m.pending = nil
	}
	return m, nil
}

func (m model) handleInputKey(msg tea.KeyMsg) (model, tea.Cmd) {
	key := msg.String()
	switch key {
	case "esc":
		if m.mode == "logFilter" {
			m.mode = "panel"
			m.input = ""
			m.panelScroll = min(m.logScrollBeforeInput, m.maxPanelScroll())
			return m, nil
		}
		if m.mode == "filter" {
			m.filter = m.filterBeforeInput
			m.resetSelection()
		}
		m.mode = ""
		m.input = ""
	case "backspace", "ctrl+h":
		if len(m.input) > 0 {
			_, size := utf8.DecodeLastRuneInString(m.input)
			m.input = m.input[:len(m.input)-size]
		}
	case "enter":
		return m.submitInput()
	case " ", "space":
		m.input += " "
	default:
		if msg.Type == tea.KeyRunes {
			m.input += string(msg.Runes)
		}
	}
	if m.mode == "logFilter" {
		m.panelScroll = 0
	}
	if m.mode == "filter" {
		m.filter = m.input
		m.resetSelection()
	}
	return m, nil
}

func (m model) submitInput() (model, tea.Cmd) {
	mode := m.mode
	value := strings.TrimSpace(m.input)
	m.mode = ""
	m.input = ""

	switch mode {
	case "filter":
		m.filter = value
		m.resetSelection()
		return m, nil
	case "logFilter":
		m.logFilter = value
		m.mode = "panel"
		m.panelScroll = min(m.panelScroll, m.maxPanelScroll())
		return m, nil
	}
	if value == "" {
		return m, nil
	}

	switch mode {
	case "run":
		return m, m.beginAction([]string{"run", "-d", value}, "Run "+value, false)
	case "pull":
		args := []string{"image", "pull", "--progress", "plain", value}
		return m, m.beginAction(args, "Pull "+value, false)
	case "create":
		kind := strings.TrimSuffix(m.kind(), "s")
		args := []string{kind, "create", value}
		return m, m.beginAction(args, "Create "+value, false)
	default:
		return m, nil
	}
}

func (m model) handleNormalKey(key string) (model, tea.Cmd) {
	if m.busy && requiresIdle(key) {
		return m, nil
	}
	switch key {
	case "q":
		return m, tea.Quit
	case "?":
		m.panelTitle = "Help"
		m.panelBody = helpText
		m.panelScroll = 0
		m.mode = "panel"
	case "j", "down":
		m.move(1)
	case "k", "up":
		m.move(-1)
	case "g", "home":
		m.resetSelection()
	case "G", "end":
		m.cursor = max(0, len(m.visible())-1)
		m.offset = max(0, m.cursor-max(1, m.pageSize())+1)
	case "pgdown":
		m.move(max(1, m.pageSize()))
	case "pgup":
		m.move(-max(1, m.pageSize()))
	case "r":
		return m, m.load()
	case "S":
		return m, m.startService()
	case "/":
		m.filterBeforeInput = m.filter
		m.mode = "filter"
		m.input = m.filter
	case "tab":
		m.pickerCursor = m.view
		m.mode = "picker"
	case "esc":
		if m.actionError {
			m.actionError = false
			m.statusError = false
			m.status = "Ready"
		} else if m.filter != "" {
			m.filter = ""
			m.resetSelection()
		} else if len(m.history) > 0 {
			last := len(m.history) - 1
			m.view = m.history[last]
			m.history = m.history[:last]
			m.resetSelection()
			return m, m.load()
		}
	case "n":
		switch m.kind() {
		case "containers":
			m.prompt("run")
		case "images":
			m.prompt("pull")
		default:
			m.prompt("create")
		}
	case "enter", "i":
		if m.service == containercli.ServiceStopped {
			return m, m.startService()
		}
		row, err := m.selected()
		if err == nil {
			args := containercli.InspectArgs(m.kind(), row.ID)
			command := m.openPanel(args, "Inspect · "+row.Name)
			return m, command
		}
	case "v", "l", "s", "x", "e":
		return m.handleContainerAction(key)
	case "d":
		row, err := m.selected()
		if err == nil {
			args := containercli.DeleteArgs(m.kind(), row.ID)
			return m, m.beginAction(args, "Delete "+row.ID, true)
		}
	}
	return m, nil
}

func requiresIdle(key string) bool {
	switch key {
	case "S", "n", "s", "x", "e", "d":
		return true
	default:
		return false
	}
}

func (m model) handleContainerAction(key string) (model, tea.Cmd) {
	if key == "s" && m.service == containercli.ServiceStopped {
		return m, m.startService()
	}
	if m.kind() != "containers" {
		return m, nil
	}
	row, err := m.selected()
	if err != nil {
		return m, nil
	}

	switch key {
	case "v":
		args := []string{
			"stats", "--format", "json", "--no-stream", row.ID,
		}
		command := m.openPanel(args, "Stats · "+row.Name)
		return m, command
	case "l":
		args := []string{"logs", "-n", "300", row.ID}
		command := m.openPanel(args, "Logs · "+row.Name)
		return m, command
	case "s":
		return m, m.beginAction([]string{"start", row.ID}, "Start "+row.Name, false)
	case "x":
		return m, m.beginAction([]string{"stop", row.ID}, "Stop "+row.Name, true)
	case "e":
		m.showActionProgress("Shell " + row.Name + "…")
		cmd := exec.Command("container", "exec", "-it", row.ID, "/bin/sh")
		return m, runInteractive(cmd, "Shell "+row.Name)
	default:
		return m, nil
	}
}

func oneLine(text string) string {
	text = strings.ReplaceAll(text, "\n", " ")
	runes := []rune(text)
	if len(runes) > 100 {
		return string(runes[:100]) + "…"
	}
	return text
}

func (m *model) switchView(next int) tea.Cmd {
	if next == m.view {
		return m.load()
	}
	m.history = append(m.history, m.view)
	m.view = next
	m.successUntil = time.Time{}
	m.listFailed = false
	m.filter = ""
	m.actionError = false
	m.resetSelection()
	return m.load()
}
