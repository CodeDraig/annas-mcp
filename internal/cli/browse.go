package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/term"
	"github.com/iosifache/annas-mcp/internal/anna"
	"github.com/iosifache/annas-mcp/internal/env"
	"github.com/iosifache/annas-mcp/internal/history"
	"github.com/mattn/go-runewidth"
	"github.com/spf13/cobra"
)

func newBrowseCommand(timeout *time.Duration) *cobra.Command {
	browse := &cobra.Command{
		Use: "browse", Short: "Open the main menu or browse search results in a terminal",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runBrowse(cmd, "", false, *timeout, nil, nil)
		},
	}
	for _, name := range []string{"books", "articles"} {
		var formats, languages []string
		command := &cobra.Command{
			Use:   name + " [query]",
			Short: "Browse " + name + " by keyword",
			Args:  cobra.MaximumNArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				var query string
				if len(args) > 0 {
					query = strings.TrimSpace(args[0])
					if query == "" {
						return errors.New("a search query is required")
					}
				}
				return runBrowse(cmd, query, name == "articles", *timeout, formats, languages)
			},
		}
		if name == "books" {
			command.Flags().StringSliceVar(&formats, "format", nil, "Book formats, e.g. epub or pdf")
			command.Flags().StringSliceVar(&languages, "language", nil, "Language codes, e.g. en or de")
		}
		browse.AddCommand(command)
	}
	return browse
}

type terminalFile interface{ Fd() uintptr }

func isTerminal(stream any) bool {
	file, ok := stream.(terminalFile)
	return ok && term.IsTerminal(file.Fd())
}

func runBrowse(cmd *cobra.Command, query string, articles bool, timeout time.Duration, formats, languages []string) error {
	input, output := cmd.InOrStdin(), cmd.OutOrStdout()
	if !isTerminal(input) || !isTerminal(output) {
		return errors.New("the terminal UI requires an interactive terminal. Use book-search or article-search for JSON")
	}
	ctx, cancel := context.WithCancel(cmd.Context())
	defer cancel()

	var program *tea.Program
	model := &browseModel{
		ctx:        ctx,
		timeout:    timeout,
		query:      query,
		persistent: query == "",
		articles:   articles,
		filters:    [2]string{strings.Join(formats, ", "), strings.Join(languages, ", ")},
		details:    make(map[string]anna.Record),
		width:      80,
		height:     24,
		notice:     func(text string) { program.Send(browseNotice(text)) },
	}
	if model.persistent {
		model.screen = browseHome
		if cmd.Name() == "books" || cmd.Name() == "articles" {
			model.openSearch(articles)
			model.form[1], model.form[2] = model.filters[0], model.filters[1]
		}
	}
	// Handle cancellation in the model so a running download can clean up
	// before the program returns and restores the terminal.
	program = tea.NewProgram(model, tea.WithInput(input), tea.WithOutput(output), tea.WithAltScreen(), tea.WithoutSignalHandler())
	stopWatching := context.AfterFunc(ctx, func() { program.Send(browseContextDone{}) })
	defer stopWatching()
	loadHistory := model.loadHistory()
	go func() { program.Send(loadHistory()) }()
	if _, err := program.Run(); err != nil {
		return err
	}
	if model.saved.Path != "" && !model.persistent {
		return reportSaved(cmd, true, "browse", model.noun(), model.saved, model.detail)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if model.interrupted {
		return context.Canceled
	}
	return nil
}

type browseScreen int

const (
	browseResults browseScreen = iota
	browseDetails
	browseFilters
	browseConfirm
	browseHome
	browseSearch
	browseHistory
	browseHistoryDetail
	browseDoctor
	browseSaved
)

type browseModel struct {
	ctx          context.Context
	timeout      time.Duration
	query        string
	articles     bool
	notice       noticeWriter
	persistent   bool
	menuSelected int
	form         [3]string
	formArticles bool
	formField    int
	formCursor   int
	formReturn   browseScreen

	session         *anna.BrowseSession
	pages           []anna.BrowsePage
	page            int
	selected        int
	screen          browseScreen
	width           int
	height          int
	scroll          int
	filters         [2]string
	draft           [2]string
	field           int
	details         map[string]anna.Record
	detail          anna.Record
	history         map[string][]history.Item
	historyErr      error
	historyItems    []history.Item
	historySelected int
	historyLoading  bool
	historyVersion  uint64
	doctor          *doctorData
	savedHistoryErr error

	cfg         *env.Env
	selection   anna.SelectedDownload
	saved       anna.SavedFile
	stop        context.CancelFunc
	closing     bool
	interrupted bool
	status      string
}

type noticeWriter func(string)

func (w noticeWriter) Write(p []byte) (int, error) {
	w(strings.TrimSpace(string(p)))
	return len(p), nil
}

type browseNotice string
type browseContextDone struct{}

type browsePageLoaded struct {
	session *anna.BrowseSession
	page    anna.BrowsePage
	err     error
}

type browseDetailLoaded struct {
	record anna.Record
	err    error
}

type browseHistoryLoaded struct {
	items   []history.Item
	err     error
	version uint64
}

type browseDownloadFinished struct {
	saved      anna.SavedFile
	err        error
	historyErr error
}

func (m *browseModel) Init() tea.Cmd {
	if m.screen == browseHome || m.screen == browseSearch {
		return nil
	}
	return m.loadPage()
}

func (m *browseModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case browseContextDone:
		return m, m.close()
	case browseNotice:
		m.status = string(msg)
	case browsePageLoaded:
		m.session = msg.session
		if msg.err == nil {
			m.pages = append(m.pages, msg.page)
			m.page, m.selected = len(m.pages)-1, 0
		}
		return m, m.complete(msg.err)
	case browseDetailLoaded:
		m.detail = msg.record
		if msg.err == nil {
			m.details[strings.ToLower(msg.record.MD5)] = msg.record
		}
		return m, m.complete(msg.err)
	case browseDownloadFinished:
		if msg.err == nil {
			m.saved, m.detail = msg.saved, m.selection.Record
			if m.persistent {
				m.screen, m.scroll, m.savedHistoryErr = browseSaved, 0, msg.historyErr
			} else {
				m.closing = true
			}
		}
		cmd := m.complete(msg.err)
		if msg.err == nil && m.persistent && !m.closing {
			return m, m.loadHistory()
		}
		return m, cmd
	case browseHistoryLoaded:
		if msg.version != m.historyVersion {
			return m, nil
		}
		m.historyErr = msg.err
		m.historyItems, m.historyLoading = msg.items, false
		m.historySelected = min(m.historySelected, max(0, len(msg.items)-1))
		m.history = make(map[string][]history.Item)
		for _, item := range msg.items {
			hash := item.AnnaMD5
			if hash == "" {
				hash = item.FileMD5
			}
			m.history[hash] = append(m.history[hash], item)
		}
	case browseDoctorLoaded:
		m.doctor = &msg.data
		return m, m.complete(msg.err)
	case tea.KeyMsg:
		return m, m.key(msg)
	}
	return m, nil
}

func (m *browseModel) key(msg tea.KeyMsg) tea.Cmd {
	key := msg.String()
	if key == "ctrl+c" {
		m.interrupted = true
		return m.close()
	}
	if m.screen == browseFilters {
		return m.filterKey(msg)
	}
	if m.screen == browseSearch {
		return m.searchKey(msg)
	}
	if key == "q" {
		return m.close()
	}
	if m.stop != nil {
		if key == "esc" {
			m.status = "Cancelling…"
			m.stop()
		}
		return nil
	}
	switch m.screen {
	case browseHome:
		return m.homeKey(key)
	case browseHistory, browseHistoryDetail, browseDoctor, browseSaved:
		return m.menuPageKey(key)
	case browseConfirm:
		switch key {
		case "y":
			m.screen, m.scroll = browseDetails, 0
			return m.download()
		case "esc", "n":
			m.screen, m.scroll = browseDetails, 0
		case "up", "down", "pgup", "pgdown":
			m.scrollDetails(key)
		}
	case browseDetails:
		switch key {
		case "esc":
			m.screen, m.status = browseResults, ""
		case "d":
			m.prepareDownload()
		case "r":
			return m.loadDetails()
		case "up", "down", "pgup", "pgdown":
			m.scrollDetails(key)
		}
	default:
		return m.resultKey(key)
	}
	return nil
}

func (m *browseModel) resultKey(key string) tea.Cmd {
	if key == "s" || key == "ctrl+f" {
		m.openSearch(m.articles)
		return nil
	}
	if key == "esc" || (key == "/" && m.persistent) {
		if m.persistent {
			m.goHome()
			return nil
		}
		return m.close()
	}
	if key == "f" && !m.articles {
		m.screen, m.draft, m.field = browseFilters, m.filters, 0
		return nil
	}
	if len(m.pages) == 0 {
		if key == "r" {
			return m.loadPage()
		}
		return nil
	}
	page := m.pages[m.page]
	switch key {
	case "left":
		if m.page > 0 {
			m.page, m.selected, m.status = m.page-1, 0, ""
		}
	case "right":
		if m.page+1 < len(m.pages) {
			m.page, m.selected, m.status = m.page+1, 0, ""
		} else if page.HasNext() {
			return m.loadPage()
		}
	case "up":
		m.selected = max(0, m.selected-1)
	case "down":
		if len(page.Records) > 0 {
			m.selected = min(m.selected+1, len(page.Records)-1)
		}
	case "enter":
		if len(page.Records) > 0 {
			m.detail, m.screen, m.scroll, m.status = page.Records[m.selected], browseDetails, 0, ""
			if detail, ok := m.details[strings.ToLower(m.detail.MD5)]; ok {
				m.detail = detail
			} else {
				return m.loadDetails()
			}
		}
	}
	return nil
}

func (m *browseModel) filterKey(msg tea.KeyMsg) tea.Cmd {
	switch msg.String() {
	case "esc":
		m.screen = browseResults
	case "tab", "shift+tab", "up", "down":
		m.field = 1 - m.field
	case "enter":
		m.screen = browseResults
		if m.draft != m.filters {
			m.filters, m.pages, m.page, m.selected = m.draft, nil, 0, 0
			return m.loadPage()
		}
	case "backspace", "ctrl+h":
		runes := []rune(m.draft[m.field])
		if len(runes) > 0 {
			m.draft[m.field] = string(runes[:len(runes)-1])
		}
	case "ctrl+u":
		m.draft[m.field] = ""
	default:
		if msg.Type == tea.KeyRunes || msg.Type == tea.KeySpace {
			m.draft[m.field] += terminalText(string(msg.Runes))
		}
	}
	return nil
}

func (m *browseModel) begin(label string) context.Context {
	ctx, stop := context.WithCancel(m.ctx)
	m.stop, m.status = stop, label
	return ctx
}

func (m *browseModel) complete(err error) tea.Cmd {
	if m.stop != nil {
		m.stop()
	}
	m.stop, m.status = nil, ""
	if err != nil {
		m.status = err.Error()
	}
	if m.closing {
		return tea.Quit
	}
	// Mirror discovery can write diagnostics to stderr while a request runs.
	// Redraw the whole frame so those writes cannot displace the page header.
	return tea.ClearScreen
}

func (m *browseModel) close() tea.Cmd {
	if m.stop == nil {
		return tea.Quit
	}
	m.closing, m.status = true, "Cancelling…"
	m.stop()
	return nil
}

func filterValues(value string) []string {
	return strings.FieldsFunc(value, func(r rune) bool { return unicode.IsSpace(r) || r == ',' })
}

func (m *browseModel) loadPage() tea.Cmd {
	ctx := m.begin("Loading search page…")
	session, query, articles, timeout, progress := m.session, m.query, m.articles, m.timeout, m.notice
	formats, languages := filterValues(m.filters[0]), filterValues(m.filters[1])
	var previous anna.BrowsePage
	if len(m.pages) > 0 {
		previous = m.pages[m.page]
	}
	return func() tea.Msg {
		if session == nil {
			var err error
			session, err = anna.NewBrowseSession(ctx, timeout, articles, progress)
			if err != nil {
				return browsePageLoaded{err: err}
			}
		}
		if previous.Number > 0 {
			page, err := session.Next(ctx, previous)
			return browsePageLoaded{session, page, err}
		}
		page, err := session.Search(ctx, query, formats, languages)
		return browsePageLoaded{session, page, err}
	}
}

func (m *browseModel) loadDetails() tea.Cmd {
	ctx := m.begin("Loading selected record…")
	record, session := m.detail, m.session
	return func() tea.Msg {
		record, err := session.Details(ctx, record)
		return browseDetailLoaded{record, err}
	}
}

func (m *browseModel) prepareDownload() {
	cfg, err := env.GetEnv()
	if err == nil {
		m.selection, err = anna.PlanSelectedDownload(cfg.DownloadPath, m.detail, m.articles)
	}
	if err != nil {
		m.status = err.Error()
		return
	}
	m.cfg, m.screen, m.scroll, m.status = cfg, browseConfirm, 0, ""
}

func (m *browseModel) download() tea.Cmd {
	ctx := m.begin("Requesting download…")
	cfg, selection, timeout, notice, persistent := m.cfg, m.selection, m.timeout, m.notice, m.persistent
	return func() tea.Msg {
		saved, err := selection.Download(ctx, cfg, timeout, func(written, total int64) {
			notice(transferProgress(written, total))
		})
		result := browseDownloadFinished{saved: saved, err: err}
		if err == nil && persistent {
			result.historyErr = history.Record(saved, selection.Record)
		}
		return result
	}
}

func (m *browseModel) noun() string {
	if m.articles {
		return "Article"
	}
	return "Book"
}

func (m *browseModel) previousSave(hash string) string {
	items := m.history[strings.ToLower(hash)]
	var alternate string
	for _, item := range items {
		if !item.Present {
			continue
		}
		if strings.EqualFold(item.FileMD5, hash) {
			return "Saved"
		}
		if item.Method == anna.MethodSciDB {
			alternate = "DOI copy present"
		} else if alternate == "" {
			alternate = "Saved with a different MD5"
		}
	}
	if alternate != "" {
		return alternate
	}
	if len(items) > 0 {
		return "Saved path missing"
	}
	return ""
}

func (m *browseModel) View() string {
	if m.height < 8 || m.width < 24 {
		return "Make the terminal larger to browse.\nq Quit"
	}
	header := m.noun() + " search · " + m.query
	if m.screen == browseResults && len(m.pages) > 0 {
		header += fmt.Sprintf(" · Page %d", m.pages[m.page].Number)
	}
	var lines []string
	var keys string
	switch m.screen {
	case browseHome:
		header, lines, keys = "Anna's Archive · Main menu", m.homeLines(), "↑↓ Select  Enter Open  q Quit"
	case browseSearch:
		header = "Search books"
		if m.formArticles {
			header = "Search papers"
		}
		lines, keys = m.searchLines(), "Tab Field  Enter Search  Esc Back  Ctrl+U Clear"
	case browseHistory:
		header, lines, keys = "Download history", m.historyLines(), "↑↓ Select  Enter Details  r Refresh  Esc Menu  q Quit"
	case browseHistoryDetail:
		header, lines, keys = "Saved file details", m.historyDetailLines(), "↑↓ Scroll  Esc Back  q Quit"
	case browseDoctor:
		header, lines, keys = "Mirror diagnostics", m.doctorLines(), "↑↓ Scroll  r Recheck  Esc Menu  q Quit"
	case browseSaved:
		header, lines, keys = "Download saved", m.savedLines(), "Enter Results  h History  Esc Menu  ↑↓ Scroll  q Quit"
	case browseFilters:
		lines = []string{"Book filters", "", "Formats    " + m.draft[0], "Languages  " + m.draft[1]}
		lines[2+m.field] = "› " + lines[2+m.field]
		keys = "Tab Change field  Enter Apply  Esc Back"
	case browseDetails:
		lines = m.detailLines()
		keys = "↑↓ Scroll  d Download  r Reload details  Esc Back  q Quit"
	case browseConfirm:
		lines = m.confirmLines()
		keys = "y Confirm download  n Back  ↑↓ Scroll"
	default:
		lines = m.resultLines()
		keys = "↑↓ Select  ←→ Page  Enter Details"
		if !m.articles {
			keys += "  f Filter"
		}
		keys += "  s Search"
		if m.persistent {
			keys += "  Esc Menu"
		}
		keys += "  q Quit"
	}
	if m.stop != nil {
		keys = "Esc Cancel request  q Quit"
	}
	status := m.status
	if status == "" && m.historyErr != nil {
		status = "Download history unavailable."
	}
	facets := ""
	if m.screen == browseResults && !m.articles {
		if m.filters[0] != "" {
			facets = "Format " + m.filters[0]
		}
		if m.filters[1] != "" {
			if facets != "" {
				facets += " · "
			}
			facets += "Language " + m.filters[1]
		}
	}
	output := []string{header, facets}
	offset := 0
	rows := m.bodyRows()
	if m.screen == browseResults {
		offset = max(0, m.selected-rows+1)
	} else if m.screen == browseHome {
		offset = max(0, m.menuSelected-rows+1)
	} else if m.screen == browseHistory {
		offset = max(0, m.historySelected-rows+1)
	} else if m.screen == browseSearch {
		offset = max(0, m.formField*2-rows+1)
	} else {
		offset = min(m.scroll, max(0, len(lines)-rows))
	}
	offset = min(offset, max(0, len(lines)-rows))
	output = append(output, lines[offset:min(len(lines), offset+rows)]...)
	output = append(output, "", status, keys)
	for i, line := range output {
		output[i] = runewidth.Truncate(terminalText(line), m.width, "…")
	}
	return strings.Join(output, "\n")
}

func (m *browseModel) bodyRows() int { return max(1, m.height-5) }

func (m *browseModel) resultLines() []string {
	if len(m.pages) == 0 {
		if m.stop != nil {
			return []string{}
		}
		return []string{"Press r to retry the search."}
	}
	page := m.pages[m.page]
	if len(page.Records) == 0 {
		return []string{"No results on this page."}
	}
	lines := make([]string, 0, len(page.Records))
	for i, record := range page.Records {
		cursor := "  "
		if i == m.selected {
			cursor = "› "
		}
		parts := make([]string, 0, 6)
		if saved := m.previousSave(record.MD5); saved != "" {
			parts = append(parts, "["+saved+"]")
		}
		parts = append(parts, record.Title)
		for _, value := range []string{record.Authors, record.Format, record.Language, record.Size} {
			if value != "" {
				parts = append(parts, value)
			}
		}
		lines = append(lines, cursor+strings.Join(parts, " · "))
	}
	return lines
}

func (m *browseModel) detailLines() []string {
	record := m.detail
	lines := []string{record.Title, ""}
	for _, field := range [][2]string{
		{"Authors", record.Authors},
		{"Publisher", record.Publisher},
		{"Journal", record.Journal},
		{"Language", record.Language},
		{"Format", record.Format},
		{"Size", record.Size},
		{"Anna MD5", record.MD5},
		{"DOI", record.DOI},
		{"ISBN", strings.Join(record.ISBNs, ", ")},
		{"History", m.previousSave(record.MD5)},
	} {
		if field[1] != "" {
			lines = append(lines, field[0]+"  "+field[1])
		}
	}
	return m.wrapLines(lines)
}

func (m *browseModel) confirmLines() []string {
	lines := []string{"Save " + m.noun(), "", m.selection.FastPath}
	if path := m.selection.SciDBPath; path != "" && path != m.selection.FastPath {
		lines = append(lines, "", "If SciDB is used", path)
	}
	return m.wrapLines(lines)
}

func (m *browseModel) wrapLines(lines []string) []string {
	var wrapped []string
	for _, line := range lines {
		wrapped = append(wrapped, strings.Split(runewidth.Wrap(terminalText(line), max(1, m.width)), "\n")...)
	}
	return wrapped
}

func (m *browseModel) scrollDetails(key string) {
	delta := 1
	if key == "pgup" || key == "pgdown" {
		delta = m.bodyRows()
	}
	if key == "up" || key == "pgup" {
		delta = -delta
	}
	lines := m.detailLines()
	if m.screen == browseConfirm {
		lines = m.confirmLines()
	} else if m.screen == browseHistoryDetail {
		lines = m.historyDetailLines()
	} else if m.screen == browseDoctor {
		lines = m.doctorLines()
	} else if m.screen == browseSaved {
		lines = m.savedLines()
	}
	m.scroll = min(max(0, m.scroll+delta), max(0, len(lines)-m.bodyRows()))
}

var _ io.Writer = noticeWriter(nil)
