package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/iosifache/annas-mcp/internal/testutil"
)

type fixtureRoundTrip func(*http.Request) (*http.Response, error)

func (f fixtureRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestDoctorReportsPublicAndDownloadHostsIndependently(t *testing.T) {
	if !testutil.InFreshProcess(t) {
		return
	}
	writeFixtureConfig(t, t.TempDir(), t.TempDir(), "configured.example", true)
	original := http.DefaultTransport
	defer func() { http.DefaultTransport = original }()

	status, body := http.StatusForbidden, "<title>DDoS-Guard Verification</title>"
	http.DefaultTransport = fixtureRoundTrip(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host + r.URL.Path {
		case "open-slum.org/annas.html":
			discovered := `<div class="card"><div class="card-header"><a class="card-title" href="https://annas-archive.test">mirror</a><span class="status-badge">PROTECTED</span></div></div>`
			return &http.Response{StatusCode: http.StatusOK, Request: r, Body: io.NopCloser(strings.NewReader(discovered))}, nil
		case "annas-archive.test/search":
			if r.URL.Query().Has("key") || r.Header.Get("Authorization") != "" {
				t.Error("public probe contained authenticated parameters")
			}
			return &http.Response{StatusCode: status, Request: r, Body: io.NopCloser(strings.NewReader(body))}, nil
		default:
			return nil, fmt.Errorf("unexpected doctor request %s", r.URL.Host+r.URL.Path)
		}
	})

	for _, want := range []string{"verification-required", "unavailable", "reachable"} {
		switch want {
		case "unavailable":
			body = "<title>Forbidden</title>"
		case "reachable":
			status, body = http.StatusOK, `<form class="js-search-form"></form>`
		}
		var out bytes.Buffer
		command := NewCommand()
		command.SetArgs([]string{"doctor"})
		command.SetOut(&out)
		command.SetErr(io.Discard)
		err := command.Execute()
		if (err != nil) != (want == "unavailable") {
			t.Fatalf("doctor %s returned %v", want, err)
		}
		var result response[doctorData]
		if err := json.Unmarshal(out.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if result.Data.PublicSearch.Host != "annas-archive.test" || result.Data.PublicSearch.Status != want ||
			result.Data.FastDownload.Host != "configured.example" || result.Data.FastDownload.Status != "configured" {
			t.Fatalf("doctor %s returned %+v", want, result)
		}
	}
}
