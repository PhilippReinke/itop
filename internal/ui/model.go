package ui

import (
	"errors"
	"os/exec"
	"strings"
	"sync/atomic"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/philippreinke/itop/internal/containercli"
)

var (
	errNoSelection = errors.New("select a resource first")
	kinds          = []string{"containers", "images", "networks", "volumes"}
)

type listMsg struct {
	requestID uint64
	kind      string
	rows      []containercli.Resource
	service   containercli.ServiceState
	err       error
}

type actionMsg struct {
	label  string
	output string
	err    error
}

type panelMsg struct {
	id   uint64
	body string
	err  error
}

type tickMsg struct{}

type model struct {
	cli         containercli.Runner
	listRequest *atomic.Uint64

	view                 int
	pickerCursor         int
	history              []int
	rows                 map[string][]containercli.Resource
	cursor               int
	offset               int
	width                int
	height               int
	filter               string
	filterBeforeInput    string
	mode                 string
	input                string
	panelTitle           string
	panelBody            string
	logFilter            string
	logScrollBeforeInput int
	panelScroll          int
	panelArgs            []string
	panelID              uint64
	panelLoading         bool

	pending      []string
	pendingLabel string
	busy         bool
	status       string
	listFailed   bool
	statusError  bool
	actionError  bool
	service      containercli.ServiceState
	lastRefresh  time.Time
	successUntil time.Time
}

func NewModel(cli containercli.Runner) model {
	return model{
		cli:         cli,
		listRequest: new(atomic.Uint64),
		rows:        make(map[string][]containercli.Resource),
		width:       80,
		height:      24,
		status:      "Loading containers…",
	}
}

func (m model) Init() tea.Cmd {
	return tea.Batch(m.load(), tick())
}

func tick() tea.Cmd {
	return tea.Tick(4*time.Second, func(time.Time) tea.Msg { return tickMsg{} })
}

func (m model) kind() string {
	return kinds[m.view]
}

func (m model) load() tea.Cmd {
	kind := m.kind()
	cli := m.cli
	requestID := m.listRequest.Add(1)
	return func() tea.Msg {
		service, err := containercli.CheckService(cli)
		if service != containercli.ServiceRunning {
			return listMsg{
				requestID: requestID, kind: kind,
				service: service, err: err,
			}
		}

		rows, err := containercli.List(cli, kind)
		return listMsg{
			requestID: requestID, kind: kind,
			rows: rows, service: service, err: err,
		}
	}
}

func (m model) selected() (containercli.Resource, error) {
	rows := m.visible()
	if m.cursor < 0 || m.cursor >= len(rows) {
		return containercli.Resource{}, errNoSelection
	}
	return rows[m.cursor], nil
}

func (m model) visible() []containercli.Resource {
	rows := m.rows[m.kind()]
	if m.filter == "" {
		return rows
	}

	needle := strings.ToLower(m.filter)
	filtered := make([]containercli.Resource, 0, len(rows))
	for _, row := range rows {
		text := row.ID + " " + row.Name + " " + row.State + " " + row.Detail
		if strings.Contains(strings.ToLower(text), needle) {
			filtered = append(filtered, row)
		}
	}
	return filtered
}

func (m *model) resetSelection() {
	m.cursor = 0
	m.offset = 0
}

func (m *model) move(delta int) {
	count := len(m.visible())
	if count == 0 {
		return
	}

	m.cursor = max(0, min(count-1, m.cursor+delta))
	page := max(1, m.pageSize())
	if m.cursor < m.offset {
		m.offset = m.cursor
	}
	if m.cursor >= m.offset+page {
		m.offset = m.cursor - page + 1
	}
}

func (m model) pageSize() int {
	return max(0, m.height-10)
}

func (m model) operation(args []string, label string) tea.Cmd {
	cli := m.cli
	return func() tea.Msg {
		output, err := containercli.Run(cli, args...)
		return actionMsg{label: label, output: output, err: err}
	}
}

func (m *model) openPanel(args []string, title string) tea.Cmd {
	m.panelID++
	m.panelTitle = title
	m.panelBody = ""
	m.panelScroll = 0
	m.panelArgs = append([]string(nil), args...)
	m.panelLoading = true
	m.mode = "panel"
	return m.fetchPanel()
}

func (m model) panelOpen() bool {
	return m.mode == "panel" || m.mode == "logFilter"
}

func (m model) isLogs() bool {
	return len(m.panelArgs) > 0 && m.panelArgs[0] == "logs"
}

func (m model) panelLines() []string {
	lines := strings.Split(m.panelBody, "\n")
	filter := m.logFilter
	if m.mode == "logFilter" {
		filter = m.input
	}
	if !m.isLogs() || filter == "" {
		return lines
	}
	needle := strings.ToLower(filter)
	matches := lines[:0]
	for _, line := range lines {
		if strings.Contains(strings.ToLower(line), needle) {
			matches = append(matches, line)
		}
	}
	return matches
}

func (m model) fetchPanel() tea.Cmd {
	cli := m.cli
	args := append([]string(nil), m.panelArgs...)
	id := m.panelID
	return func() tea.Msg {
		output, err := containercli.Run(cli, args...)
		return panelMsg{
			id: id, body: containercli.PrettyJSON(output), err: err,
		}
	}
}

func (m *model) beginAction(args []string, label string, confirm bool) tea.Cmd {
	if m.busy {
		return nil
	}
	if confirm {
		m.pending = args
		m.pendingLabel = label
		m.mode = "confirm"
		return nil
	}

	m.showActionProgress(label + "…")
	return m.operation(args, label)
}

func (m *model) showActionProgress(status string) {
	m.busy = true
	m.actionError = false
	m.statusError = false
	m.successUntil = time.Time{}
	m.status = status
}

func (m *model) startService() tea.Cmd {
	if m.busy {
		return nil
	}
	m.showActionProgress("Starting Apple container service…")
	cmd := exec.Command("container", "system", "start")
	return runInteractive(cmd, "Start container service")
}

func (m *model) prompt(kind string) {
	m.mode = kind
	m.input = ""
}
