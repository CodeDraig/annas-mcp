package cli

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/iosifache/annas-mcp/internal/testutil"
)

func TestBrowseProgramProcessesItsFirstPage(t *testing.T) {
	if !testutil.InFreshProcess(t) {
		return
	}
	writeFixtureConfig(t, t.TempDir(), t.TempDir(), "annas-archive.test", false)
	const hash = "0123456789abcdef0123456789abcdef"
	previous := http.DefaultTransport
	defer func() { http.DefaultTransport = previous }()
	http.DefaultTransport = fixtureRoundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/search" {
			return nil, fmt.Errorf("unexpected browse request %s", r.URL.Path)
		}
		body := fmt.Sprintf(`<div><a href="/md5/%[1]s"></a><div class="max-w-full"><a href="/md5/%[1]s">First result</a></div></div>`, hash)
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	})

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	model := &browseModel{ctx: ctx, timeout: time.Second, query: "fixture", width: 80, height: 24, notice: func(string) {}}
	var loaded browsePageLoaded
	program := tea.NewProgram(model, tea.WithContext(ctx), tea.WithInput(nil), tea.WithOutput(io.Discard),
		tea.WithoutRenderer(), tea.WithoutSignalHandler(), tea.WithFilter(func(_ tea.Model, msg tea.Msg) tea.Msg {
			if page, ok := msg.(browsePageLoaded); ok {
				loaded = page
				return tea.QuitMsg{}
			}
			return msg
		}))
	if _, err := program.Run(); err != nil {
		t.Fatal(err)
	}
	if loaded.err != nil || len(loaded.page.Records) != 1 || loaded.page.Records[0].MD5 != hash {
		t.Fatalf("first page %+v, error %v", loaded.page, loaded.err)
	}
}
