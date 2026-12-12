package cli

import (
	"bytes"
	"context"
	"crypto/md5"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/iosifache/annas-mcp/internal/anna"
	"github.com/iosifache/annas-mcp/internal/history"
	"github.com/iosifache/annas-mcp/internal/testutil"
)

func testTUIModel() *browseModel {
	return &browseModel{
		ctx: context.Background(), timeout: time.Second, persistent: true,
		screen: browseHome, width: 80, height: 24,
		details: make(map[string]anna.Record), notice: func(string) {},
	}
}

func tuiKey(key string) tea.KeyMsg {
	types := map[string]tea.KeyType{
		"enter": tea.KeyEnter, "esc": tea.KeyEsc, "up": tea.KeyUp, "down": tea.KeyDown,
		"tab": tea.KeyTab, "left": tea.KeyLeft, "right": tea.KeyRight, "backspace": tea.KeyBackspace,
		"home": tea.KeyHome, "end": tea.KeyEnd, "delete": tea.KeyDelete, "ctrl+u": tea.KeyCtrlU,
		"ctrl+c": tea.KeyCtrlC,
	}
	if kind, ok := types[key]; ok {
		return tea.KeyMsg{Type: kind}
	}
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(key)}
}

func tuiStep(t *testing.T, model *browseModel, key string) {
	t.Helper()
	_, cmd := model.Update(tuiKey(key))
	for cmd != nil {
		msg := cmd()
		if _, quit := msg.(tea.QuitMsg); quit {
			t.Fatalf("key %q unexpectedly closed the TUI", key)
		}
		_, cmd = model.Update(msg)
	}
}

func TestTUICommandsLaunchWithoutQuery(t *testing.T) {
	for _, args := range [][]string{{"tui"}, {"browse"}, {"browse", "books"}, {"browse", "articles"}} {
		t.Run(strings.Join(args, "_"), func(t *testing.T) {
			cmd := NewCommand()
			cmd.SetArgs(args)
			cmd.SetIn(strings.NewReader(""))
			cmd.SetOut(&bytes.Buffer{})
			cmd.SetErr(io.Discard)
			err := cmd.Execute()
			if err == nil || !strings.Contains(err.Error(), "requires an interactive terminal") {
				t.Fatalf("expected to reach terminal launch without a query, got %v", err)
			}
		})
	}
}

func TestTUIHomeAndSearchEditor(t *testing.T) {
	m := testTUIModel()
	if cmd := m.Init(); cmd != nil {
		t.Fatal("main menu started a request without a user action")
	}
	for _, want := range []string{"Main menu", "Search books", "Search papers", "Download history", "Mirror diagnostics", "Quit"} {
		if !strings.Contains(m.View(), want) {
			t.Fatalf("home does not show %q", want)
		}
	}
	tuiStep(t, m, "enter")
	tuiStep(t, m, "enter")
	if m.screen != browseSearch || m.status != "Enter a search query." || m.stop != nil {
		t.Fatalf("empty query did not stay on the search form: %+v", m)
	}
	// q is text in a form. Unicode insertion and deletion use rune positions.
	tuiStep(t, m, "q語")
	tuiStep(t, m, "left")
	tuiStep(t, m, "u")
	tuiStep(t, m, "delete")
	if m.form[0] != "qu" || !strings.Contains(m.View(), "qu│") {
		t.Fatalf("editor has %q, view %s", m.form[0], m.View())
	}
	tuiStep(t, m, "ctrl+u")
	tuiStep(t, m, strings.Repeat("界", 100))
	if !strings.Contains(m.View(), "│") {
		t.Fatal("long query hid the insertion point")
	}
	tuiStep(t, m, "esc")
	if m.screen != browseHome || m.query != "" {
		t.Fatal("cancelling a draft changed the active search")
	}
	tuiStep(t, m, "down")
	tuiStep(t, m, "enter")
	if !strings.Contains(m.View(), "Search papers") || strings.Contains(m.View(), "Formats") {
		t.Fatalf("paper form is incorrect: %s", m.View())
	}
	if cmd := m.Init(); cmd != nil {
		t.Fatal("search form started a request before submission")
	}
}

func TestTUIMenuSearchDownloadHistoryAndDoctor(t *testing.T) {
	if !testutil.InFreshProcess(t) {
		return
	}
	const payload = "%PDF-1.7\nTUI download fixture"
	hash := fmt.Sprintf("%x", md5.Sum([]byte(payload)))
	const other = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	folder := t.TempDir()
	writeFixtureConfig(t, t.TempDir(), folder, "annas-archive.test", false)
	previous := http.DefaultTransport
	defer func() { http.DefaultTransport = previous }()
	var searches, details, links, files int
	var paperRequest bool
	http.DefaultTransport = fixtureRoundTrip(func(r *http.Request) (*http.Response, error) {
		var body string
		switch r.URL.Path {
		case "/search":
			body = `<form class="js-search-form"></form>`
			if r.URL.Query().Get("q") == "quartz books" {
				searches++
				if r.URL.Query().Get("ext") != "pdf" || r.URL.Query().Get("lang") != "en" || r.URL.Query().Get("index") == "journals" {
					t.Errorf("book form sent wrong filters: %s", r.URL.RawQuery)
				}
			} else if r.URL.Query().Get("q") == "paper query" {
				searches++
				paperRequest = r.URL.Query().Get("index") == "journals" && !r.URL.Query().Has("ext") && !r.URL.Query().Has("content")
			}
			for i, id := range []string{other, hash} {
				body += fmt.Sprintf(`<div><a href="/md5/%s"></a><div class="max-w-full"><a href="/md5/%s">Result %d</a></div></div>`, id, id, i+1)
			}
		case "/md5/" + hash:
			details++
			body = `<title>Selected book - Anna's Archive</title>
				<a href="/search?q=Author"><span class="icon-[mdi--user-edit]"></span>Fixture Author</a>
				<div class="text-gray-800 font-semibold text-sm">English [en] · PDF · 1MB</div>`
		case "/dyn/api/fast_download.json":
			links++
			if r.URL.Query().Get("md5") != hash {
				t.Error("download did not use the selected record")
			}
			body = `{"download_url":"https://annas-archive.test/file"}`
		case "/file":
			files++
			body = payload
		default:
			return nil, fmt.Errorf("unexpected TUI request %s", r.URL.Path)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	})

	m := testTUIModel()
	tuiStep(t, m, "enter")
	tuiStep(t, m, "quartz books")
	tuiStep(t, m, "tab")
	tuiStep(t, m, "pdf")
	tuiStep(t, m, "tab")
	tuiStep(t, m, "en")
	tuiStep(t, m, "enter")
	if searches != 1 || details != 0 || len(m.pages) != 1 || len(m.pages[0].Records) != 2 || m.status != "" {
		t.Fatalf("search failed or eagerly fetched details: searches=%d details=%d view=%s", searches, details, m.View())
	}
	tuiStep(t, m, "down")
	tuiStep(t, m, "enter")
	if details != 1 || m.detail.MD5 != hash || m.screen != browseDetails {
		t.Fatalf("wrong selected details: %+v", m.detail)
	}
	tuiStep(t, m, "d")
	path := filepath.Join(folder, "Selected book - Fixture Author.pdf")
	if m.screen != browseConfirm || m.selection.FastPath != path || links != 0 {
		t.Fatalf("wrong preview: %+v", m.selection)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("file appeared before confirmation: %v", err)
	}
	tuiStep(t, m, "y")
	if m.screen != browseSaved || m.closing || m.status != "" || links != 1 || files != 1 {
		t.Fatalf("save did not stay in the TUI: %s", m.View())
	}
	content, err := os.ReadFile(path)
	if err != nil || string(content) != payload {
		t.Fatalf("saved contents %q: %v", content, err)
	}
	items, err := history.List(hash)
	if err != nil || len(items) != 1 || !items[0].Present || items[0].Path != path || items[0].FileMD5 != hash {
		t.Fatalf("history was not recorded before returning to UI: %+v, %v", items, err)
	}
	tuiStep(t, m, "h")
	if !strings.Contains(m.View(), "[present] Selected book") {
		t.Fatalf("saved file missing from TUI history: %s", m.View())
	}
	tuiStep(t, m, "enter")
	if !strings.Contains(strings.ReplaceAll(m.View(), "\n", ""), path) || !strings.Contains(m.View(), hash) {
		t.Fatalf("history lacks path or provenance: %s", m.View())
	}
	tuiStep(t, m, "esc")
	tuiStep(t, m, "esc")
	// Resume results preserves the selected row after visiting other pages.
	for i := 0; i < 4; i++ {
		tuiStep(t, m, "down")
	}
	tuiStep(t, m, "enter")
	if m.screen != browseResults || m.selected != 1 || !strings.Contains(m.View(), "[Saved]") {
		t.Fatalf("menu lost the result selection or save badge: %s", m.View())
	}
	tuiStep(t, m, "esc")
	for i := 0; i < 3; i++ {
		tuiStep(t, m, "down")
	}
	tuiStep(t, m, "enter")
	if m.screen != browseDoctor || m.doctor == nil || m.doctor.PublicSearch.Status != "reachable" || m.doctor.FastDownload.Status != "configured" {
		t.Fatalf("menu diagnostics failed: %s", m.View())
	}
	tuiStep(t, m, "esc")
	tuiStep(t, m, "down")
	tuiStep(t, m, "enter")
	tuiStep(t, m, "paper query")
	tuiStep(t, m, "enter")
	if !m.articles || !paperRequest || searches != 2 || m.status != "" {
		t.Fatalf("book session leaked into paper search: %s", m.View())
	}
	tuiStep(t, m, "esc")
	_, quit := m.Update(tuiKey("q"))
	if quit == nil {
		t.Fatal("q did not close the main menu")
	}
	if _, ok := quit().(tea.QuitMsg); !ok {
		t.Fatal("q returned the wrong command")
	}
}

func TestTUIHistoryReloadAndSmallWindow(t *testing.T) {
	m := testTUIModel()
	m.screen, m.historySelected, m.height = browseHistory, 40, 8
	m.historyLoading = true
	if !strings.Contains(m.View(), "Loading download history") {
		t.Fatal("history refresh disappeared when selection exceeded loading rows")
	}
	m.historyLoading, m.historyErr = false, errors.New("unreadable history")
	if !strings.Contains(m.View(), "Could not read") {
		t.Fatal("history error disappeared off screen")
	}
	m.Update(browseHistoryLoaded{items: []history.Item{}})
	if m.historySelected != 0 || !strings.Contains(m.View(), "No saved downloads") {
		t.Fatal("empty refresh retained an invalid selection")
	}
	m.historyVersion = 2
	m.Update(browseHistoryLoaded{items: []history.Item{{Entry: history.Entry{Title: "New save"}}}, version: 2})
	m.Update(browseHistoryLoaded{version: 1})
	if !strings.Contains(m.View(), "New save") {
		t.Fatal("an older history load hid the newly saved file")
	}
}

func TestTUICancelWaitsForPendingRequest(t *testing.T) {
	m := testTUIModel()
	ctx := m.begin("Loading search page…")
	m.screen = browseResults
	tuiStep(t, m, "esc")
	if ctx.Err() != context.Canceled || m.closing {
		t.Fatal("escape did not cancel just the pending request")
	}
	m.Update(browsePageLoaded{err: context.Canceled})
	tuiStep(t, m, "esc")
	if m.screen != browseHome {
		t.Fatal("cancelled search could not return to the menu")
	}
	ctx = m.begin("Downloading…")
	_, cmd := m.Update(tuiKey("ctrl+c"))
	if cmd != nil || !m.closing || ctx.Err() != context.Canceled {
		t.Fatal("interrupt exited before the pending command cleaned up")
	}
	_, cmd = m.Update(browseDownloadFinished{err: context.Canceled})
	if cmd == nil {
		t.Fatal("cancelled download did not exit after cleanup")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Fatal("cleanup did not return quit")
	}
}
