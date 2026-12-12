package cli

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iosifache/annas-mcp/internal/anna"
	"github.com/iosifache/annas-mcp/internal/testutil"
)

func TestArticleDownloadCancellationAndFallback(t *testing.T) {
	if !testutil.InFreshProcess(t) {
		return
	}
	var mode atomic.Value
	mode.Store("cancel")
	var fallbackCalls atomic.Int32
	var server *httptest.Server
	server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "fast_download.json") {
			if mode.Load() == "cancel" {
				<-r.Context().Done()
				return
			}
			json.NewEncoder(w).Encode(map[string]string{"download_url": server.URL + "/file"})
			return
		}
		if r.URL.Path == "/file" {
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, "<html><title>Error</title></html>")
			return
		}
		fallbackCalls.Add(1)
		w.Header().Set("Content-Type", "application/pdf")
		fmt.Fprint(w, "%PDF-1.7\nfallback")
	}))
	defer server.Close()
	previous := http.DefaultTransport
	http.DefaultTransport = server.Client().Transport
	defer func() { http.DefaultTransport = previous }()
	config := t.TempDir()
	folder := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", config)
	if err := os.MkdirAll(filepath.Join(config, "annas-cli"), 0700); err != nil {
		t.Fatal(err)
	}
	settings := fmt.Sprintf("ANNAS_SECRET_KEY=test-key\nANNAS_DOWNLOAD_PATH=%s\nANNAS_BASE_URL=%s\nANNAS_AUTO_BASE_URL=false\n", folder, strings.TrimPrefix(server.URL, "https://"))
	if err := os.WriteFile(filepath.Join(config, "annas-cli", ".env"), []byte(settings), 0600); err != nil {
		t.Fatal(err)
	}
	for _, scenario := range []string{"cancel", "html"} {
		t.Run(scenario, func(t *testing.T) {
			mode.Store(scenario)
			command := newCommand(operations{lookupDOI: func(context.Context, string, time.Duration) (*anna.Paper, error) {
				return &anna.Paper{Title: "Article", Hash: "hash", DownloadURL: server.URL + "/scidb"}, nil
			}})
			var output bytes.Buffer
			command.SetOut(&output)
			command.SetErr(&bytes.Buffer{})
			command.SetArgs([]string{"article-download", "10.1/test"})
			ctx := context.Background()
			if scenario == "cancel" {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, 50*time.Millisecond)
				defer cancel()
			}
			err := command.ExecuteContext(ctx)
			if scenario == "cancel" {
				if !errors.Is(err, context.DeadlineExceeded) || output.Len() != 0 || fallbackCalls.Load() != 0 {
					t.Fatalf("cancellation: err=%v stdout=%s fallback=%d", err, output.String(), fallbackCalls.Load())
				}
				files, _ := os.ReadDir(folder)
				if len(files) != 0 {
					t.Fatal("cancel created file")
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				var result response[downloadData]
				if err := json.Unmarshal(output.Bytes(), &result); err != nil {
					t.Fatal(err)
				}
				if result.Data.Method != "scidb" || fallbackCalls.Load() != 1 {
					t.Fatalf("fallback result: %+v calls=%d", result, fallbackCalls.Load())
				}
				body, err := os.ReadFile(result.Data.Path)
				if err != nil || string(body) != "%PDF-1.7\nfallback" {
					t.Fatalf("fallback body %q %v", body, err)
				}
			}
		})
	}
}

func TestArticleDownloadByMD5RetriesAndRecordsProvenance(t *testing.T) {
	if !testutil.InFreshProcess(t) {
		return
	}
	const doi = "10.1234/selected?x&literal%23"
	const fastPayload = "original archive file"
	const sciDBPayload = "%PDF-1.7\nalternate DOI copy"
	hash := fmt.Sprintf("%x", md5.Sum([]byte(fastPayload)))
	var mode, apiCalls, fileCalls, sciDBCalls atomic.Int32
	var server *httptest.Server
	server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/md5/" + hash:
			title := "Selected title"
			if mode.Load() == 1 {
				title = "Fallback title"
			}
			fmt.Fprintf(w, `<title>%s - Anna's Archive</title>
				<a href="/search?q=Author"><span class="icon-[mdi--user-edit]"></span>Actual Author</a>
				<div class="text-gray-800 font-semibold text-sm">English [en] · DJVU · 2MB</div>
				<div class="js-md5-codes-container"><div role="tabpanel"><div><strong>DOI:</strong>
				<span class="whitespace-nowrap"><button>Copy</button><span>%s</span></span></div></div></div>`, title, html.EscapeString(doi))
		case "/dyn/api/fast_download.json":
			apiCalls.Add(1)
			if r.URL.Query().Get("md5") != hash || r.URL.Query().Get("key") != "test-key" {
				t.Error("fast download did not receive the selected hash and test key")
			}
			json.NewEncoder(w).Encode(map[string]string{"download_url": server.URL + "/file?token=fixture"})
		case "/file":
			attempt := fileCalls.Add(1)
			if r.URL.Query().Get("token") != "fixture" || r.URL.Query().Has("key") {
				t.Error("expected resolved file URL without the API key")
			}
			if mode.Load() == 1 {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			if attempt == 1 {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			fmt.Fprint(w, fastPayload)
		case "/scidb":
			sciDBCalls.Add(1)
			if r.URL.Query().Get("doi") != doi || r.URL.Query().Has("key") {
				t.Error("SciDB did not receive the selected raw DOI")
			}
			fmt.Fprint(w, sciDBPayload)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	previous := http.DefaultTransport
	http.DefaultTransport = server.Client().Transport
	defer func() { http.DefaultTransport = previous }()

	config, folder := t.TempDir(), t.TempDir()
	writeFixtureConfig(t, config, folder, strings.TrimPrefix(server.URL, "https://"), false)
	run := func(args ...string) ([]byte, error) {
		command := NewCommand()
		var out bytes.Buffer
		command.SetOut(&out)
		command.SetErr(&bytes.Buffer{})
		command.SetArgs(args)
		err := command.Execute()
		return out.Bytes(), err
	}

	for i, tc := range []struct {
		title, ext, method, payload string
	}{
		{"Selected title", "djvu", anna.MethodFastDownload, fastPayload},
		{"Fallback title", "pdf", anna.MethodSciDB, sciDBPayload},
	} {
		mode.Store(int32(i))
		data, err := run("article-download", "--md5", strings.ToUpper(hash))
		if err != nil {
			t.Fatal(err)
		}
		var result response[downloadData]
		if err := json.Unmarshal(data, &result); err != nil {
			t.Fatal(err)
		}
		wantPath := filepath.Join(folder, tc.title+" - Actual Author."+tc.ext)
		if result.Data.Path != wantPath || result.Data.Method != tc.method {
			t.Fatalf("unexpected download: %+v", result)
		}
		content, err := os.ReadFile(wantPath)
		if err != nil || string(content) != tc.payload {
			t.Fatalf("stored payload %q: %v", content, err)
		}
	}
	if apiCalls.Load() != 2 || fileCalls.Load() != 3 || sciDBCalls.Load() != 1 {
		t.Fatalf("requests: links=%d files=%d SciDB=%d", apiCalls.Load(), fileCalls.Load(), sciDBCalls.Load())
	}
	mode.Store(0)
	if _, err := run("article-download", "--md5", hash); !errors.Is(err, os.ErrExist) || apiCalls.Load() != 2 {
		t.Fatalf("collision ran another authenticated request: %v, count %d", err, apiCalls.Load())
	}
	if _, err := run("article-download", "--md5", hash, "--doi", "10.1234/wrong"); err == nil || apiCalls.Load() != 2 {
		t.Fatalf("conflicting DOI did not stop the transfer: %v, count %d", err, apiCalls.Load())
	}

	data, err := run("history", hash)
	if err != nil {
		t.Fatal(err)
	}
	var saved response[historyData]
	if err := json.Unmarshal(data, &saved); err != nil {
		t.Fatal(err)
	}
	if len(saved.Data.Entries) != 2 {
		t.Fatalf("wrong number of entries: %+v", saved)
	}
	fallback, original := saved.Data.Entries[0], saved.Data.Entries[1]
	if fallback.AnnaMD5 != hash || fallback.FileMD5 != fmt.Sprintf("%x", md5.Sum([]byte(sciDBPayload))) ||
		fallback.DOI != doi || fallback.Method != anna.MethodSciDB || !fallback.Present ||
		original.AnnaMD5 != hash || original.FileMD5 != hash || original.Method != anna.MethodFastDownload || !original.Present {
		t.Fatalf("incorrect history: %+v", saved)
	}
	if err := os.Remove(original.Path); err != nil {
		t.Fatal(err)
	}
	data, err = run("history", hash)
	if err != nil || json.Unmarshal(data, &saved) != nil || len(saved.Data.Entries) != 2 || saved.Data.Entries[1].Present {
		t.Fatalf("missing path not reported by history: %s, %v", data, err)
	}
}

func writeFixtureConfig(t *testing.T, config, folder, host string, auto bool) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", config)
	if err := os.MkdirAll(filepath.Join(config, "annas-cli"), 0o700); err != nil {
		t.Fatal(err)
	}
	settings := fmt.Sprintf("ANNAS_SECRET_KEY=test-key\nANNAS_DOWNLOAD_PATH=%s\nANNAS_BASE_URL=%s\nANNAS_AUTO_BASE_URL=%t\n", folder, host, auto)
	if err := os.WriteFile(filepath.Join(config, "annas-cli", ".env"), []byte(settings), 0o600); err != nil {
		t.Fatal(err)
	}
}
