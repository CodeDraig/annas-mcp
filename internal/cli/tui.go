package cli

import (
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/iosifache/annas-mcp/internal/history"
	"github.com/mattn/go-runewidth"
	"github.com/spf13/cobra"
)

func newTUICommand(timeout *time.Duration) *cobra.Command {
	return &cobra.Command{
		Use: "tui", Short: "Open the terminal UI main menu",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runBrowse(cmd, "", false, *timeout, nil, nil)
		},
	}
}

func (m *browseModel) menuItems() []string {
	items := []string{"Search books", "Search papers", "Download history", "Mirror diagnostics"}
	if m.query != "" {
		items = append(items, "Resume results")
	}
	return append(items, "Quit")
}

func (m *browseModel) homeLines() []string {
	items := m.menuItems()
	for i := range items {
		if i == m.menuSelected {
			items[i] = "› " + items[i]
		} else {
			items[i] = "  " + items[i]
		}
	}
	return items
}

func (m *browseModel) goHome() {
	m.screen, m.scroll, m.status, m.menuSelected = browseHome, 0, "", 0
}

func (m *browseModel) homeKey(key string) tea.Cmd {
	items := m.menuItems()
	switch key {
	case "up", "k", "shift+tab":
		m.menuSelected = (m.menuSelected + len(items) - 1) % len(items)
	case "down", "j", "tab":
		m.menuSelected = (m.menuSelected + 1) % len(items)
	case "enter":
		switch items[m.menuSelected] {
		case "Search books":
			m.openSearch(false)
		case "Search papers":
			m.openSearch(true)
		case "Download history":
			m.screen, m.scroll, m.status = browseHistory, 0, ""
			return m.loadHistory()
		case "Mirror diagnostics":
			m.screen, m.scroll = browseDoctor, 0
			return m.loadDoctor()
		case "Resume results":
			m.screen, m.status = browseResults, ""
		case "Quit":
			return m.close()
		}
	}
	return nil
}

func (m *browseModel) openSearch(articles bool) {
	m.formReturn = m.screen
	m.screen, m.formArticles, m.formField, m.status = browseSearch, articles, 0, ""
	m.form = [3]string{}
	if articles == m.articles {
		m.form[0] = m.query
		if !articles {
			m.form[1], m.form[2] = m.filters[0], m.filters[1]
		}
	}
	m.formCursor = len([]rune(m.form[0]))
}

func (m *browseModel) searchKey(msg tea.KeyMsg) tea.Cmd {
	fields := 3
	if m.formArticles {
		fields = 1
	}
	value := []rune(m.form[m.formField])
	switch msg.String() {
	case "esc":
		m.screen, m.status = m.formReturn, ""
	case "tab", "down", "shift+tab", "up":
		delta := 1
		if msg.String() == "shift+tab" || msg.String() == "up" {
			delta = -1
		}
		m.formField = (m.formField + fields + delta) % fields
		m.formCursor = len([]rune(m.form[m.formField]))
	case "enter", "ctrl+s":
		query := strings.TrimSpace(m.form[0])
		if query == "" {
			m.formField, m.formCursor, m.status = 0, len([]rune(m.form[0])), "Enter a search query."
			return nil
		}
		m.query, m.articles, m.filters = query, m.formArticles, [2]string{m.form[1], m.form[2]}
		// A session fixes the search kind. Discard it when starting a search
		// so switching from books to papers cannot reuse the book endpoint.
		m.session, m.pages, m.page, m.selected = nil, nil, 0, 0
		m.screen, m.scroll = browseResults, 0
		return m.loadPage()
	case "left":
		m.formCursor = max(0, m.formCursor-1)
	case "right":
		m.formCursor = min(len(value), m.formCursor+1)
	case "home", "ctrl+a":
		m.formCursor = 0
	case "end", "ctrl+e":
		m.formCursor = len(value)
	case "backspace", "ctrl+h":
		if m.formCursor > 0 {
			value = append(value[:m.formCursor-1], value[m.formCursor:]...)
			m.formCursor--
			m.form[m.formField], m.status = string(value), ""
		}
	case "delete":
		if m.formCursor < len(value) {
			value = append(value[:m.formCursor], value[m.formCursor+1:]...)
			m.form[m.formField], m.status = string(value), ""
		}
	case "ctrl+u":
		m.form[m.formField], m.formCursor, m.status = "", 0, ""
	case "ctrl+k":
		m.form[m.formField], m.status = string(value[:m.formCursor]), ""
	default:
		if msg.Type == tea.KeyRunes || msg.Type == tea.KeySpace {
			text := terminalText(string(msg.Runes))
			m.form[m.formField] = string(value[:m.formCursor]) + text + string(value[m.formCursor:])
			m.formCursor += len([]rune(text))
			m.status = ""
		}
	}
	return nil
}

func (m *browseModel) searchLines() []string {
	labels := []string{"Query      ", "Formats    ", "Languages  "}
	if m.formArticles {
		labels = labels[:1]
	}
	var lines []string
	for i, label := range labels {
		prefix, value := "  ", m.form[i]
		if i == m.formField {
			prefix = "› "
			runes := []rune(value)
			before := string(runes[:m.formCursor])
			// Keep the insertion point visible when the query exceeds the width.
			for runewidth.StringWidth(before) > max(1, m.width-len(label)-4) {
				before = string([]rune(before)[1:])
			}
			value = before + "│" + string(runes[m.formCursor:])
		}
		lines = append(lines, prefix+label+value, "")
	}
	if !m.formArticles {
		lines = append(lines, "Formats: epub, pdf · Languages: en, de", "Leave filters blank for any format or language.")
	}
	return lines
}

func (m *browseModel) loadHistory() tea.Cmd {
	m.historyLoading = true
	m.historyVersion++
	version := m.historyVersion
	return func() tea.Msg {
		items, err := history.List("")
		return browseHistoryLoaded{items: items, err: err, version: version}
	}
}

func (m *browseModel) historyLines() []string {
	if m.historyLoading {
		return []string{"Loading download history…"}
	}
	if m.historyErr != nil {
		return m.wrapLines([]string{"Could not read download history", m.historyErr.Error(), "Press r to retry."})
	}
	if len(m.historyItems) == 0 {
		return []string{"No saved downloads."}
	}
	lines := make([]string, 0, len(m.historyItems))
	for i, item := range m.historyItems {
		prefix, state := "  ", "present"
		if i == m.historySelected {
			prefix = "› "
		}
		if !item.Present {
			state = "missing"
		}
		title := item.Title
		if title == "" {
			title = item.Path
		}
		lines = append(lines, prefix+"["+state+"] "+title+" · "+item.Authors)
	}
	return lines
}

func (m *browseModel) historyDetailLines() []string {
	if len(m.historyItems) == 0 {
		return []string{"No saved downloads."}
	}
	item := m.historyItems[m.historySelected]
	state := "present"
	if !item.Present {
		state = "missing"
	}
	lines := []string{item.Title, item.Authors, "", item.Path, "", "File " + state, "Method " + item.Method,
		"Saved " + item.SavedAt.Local().Format(time.RFC3339), "Anna MD5 " + item.AnnaMD5, "File MD5 " + item.FileMD5}
	if item.DOI != "" {
		lines = append(lines, "DOI "+item.DOI)
	}
	if len(item.ISBNs) > 0 {
		lines = append(lines, "ISBN "+strings.Join(item.ISBNs, ", "))
	}
	return m.wrapLines(lines)
}

type browseDoctorLoaded struct {
	data doctorData
	err  error
}

func (m *browseModel) loadDoctor() tea.Cmd {
	ctx := m.begin("Checking public search and download configuration…")
	timeout := m.timeout
	m.doctor = nil
	return func() tea.Msg {
		return browseDoctorLoaded{data: collectDiagnostics(ctx, timeout), err: ctx.Err()}
	}
}

func (m *browseModel) doctorLines() []string {
	if m.doctor == nil {
		return nil
	}
	search, fast := m.doctor.PublicSearch, m.doctor.FastDownload
	lines := []string{"Public search", diagnosticLine(search.Host, search.Status, search.Detail)}
	if search.FinalHost != "" && search.FinalHost != search.Host {
		lines = append(lines, "Redirected to "+search.FinalHost)
	}
	lines = append(lines, "", "Browser verification", search.Verification, "", "Fast-download configuration",
		diagnosticLine(fast.Host, fast.Status, fast.Detail))
	return m.wrapLines(lines)
}

func (m *browseModel) savedLines() []string {
	lines := []string{m.detail.Title, "", m.saved.Path, "", "Method " + m.saved.Method, "MD5 " + m.saved.MD5}
	if m.savedHistoryErr != nil {
		lines = append(lines, "", "Could not record download history", m.savedHistoryErr.Error())
	} else {
		lines = append(lines, "", "Recorded in download history.")
	}
	return m.wrapLines(lines)
}

func (m *browseModel) menuPageKey(key string) tea.Cmd {
	if key == "esc" {
		if m.screen == browseHistoryDetail {
			m.screen, m.scroll = browseHistory, 0
		} else {
			m.goHome()
		}
		return nil
	}
	switch m.screen {
	case browseHistory:
		switch key {
		case "up", "k":
			m.historySelected = max(0, m.historySelected-1)
		case "down", "j":
			m.historySelected = min(max(0, len(m.historyItems)-1), m.historySelected+1)
		case "enter":
			if !m.historyLoading && m.historyErr == nil && len(m.historyItems) > 0 {
				m.screen, m.scroll = browseHistoryDetail, 0
			}
		case "r":
			if !m.historyLoading {
				return m.loadHistory()
			}
		}
	case browseDoctor:
		if key == "r" {
			m.scroll = 0
			return m.loadDoctor()
		}
	case browseSaved:
		switch key {
		case "enter":
			m.screen, m.scroll, m.status = browseResults, 0, ""
		case "h":
			m.screen, m.scroll, m.status = browseHistory, 0, ""
			return m.loadHistory()
		}
	}
	if m.screen != browseHistory {
		switch key {
		case "up", "down", "pgup", "pgdown":
			m.scrollDetails(key)
		}
	}
	return nil
}
