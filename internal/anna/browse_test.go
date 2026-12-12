package anna

import (
	"context"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/iosifache/annas-mcp/internal/mirror"
)

func TestBrowsePagesAndSelectedRecord(t *testing.T) {
	t.Parallel()
	const host = "annas-archive.test"
	hash := strings.Repeat("a", 32)
	other := strings.Repeat("b", 32)
	filters := mirror.BookSearchFilters()
	filters["ext"] = []string{"epub", "pdf"}
	filters["lang"] = []string{"en"}
	next := searchStartURL(host, "paper & books", filters, 2)
	loader := &fakePageLoader{responses: []loaderResponse{
		{html: searchResultHTML(hash, "Selected", "An Author", "A Press", "English [en] · EPUB · 1MB") + searchPaginationHTML(1, next)},
		{html: searchResultHTML(other, "Same title", "An Author", "A Press", "English [en] · PDF · 1MB") + searchPaginationHTML(2, "")},
		{html: `<title>Selected - Anna's Archive</title><div class="js-md5-codes-container">
			<div role="tabpanel"><div><strong>ISBN:</strong><span class="whitespace-nowrap"><button>Copy</button><span>978-0-306-40615-7</span></span></div></div>
		</div>`},
	}}
	session := BrowseSession{baseURL: host, loader: loader, timeout: time.Second}
	first, err := session.Search(context.Background(), "paper & books", []string{"EPUB", "pdf"}, []string{"en"})
	if err != nil || !first.HasNext() || len(first.Records) != 1 || len(loader.urls) != 1 {
		t.Fatalf("first page %+v, requests %v, error %v", first, loader.urls, err)
	}
	start, err := url.Parse(loader.urls[0])
	if err != nil || strings.Join(start.Query()["ext"], ",") != "epub,pdf" || start.Query().Get("lang") != "en" {
		t.Fatalf("book filters missing from %s", loader.urls[0])
	}
	second, err := session.Next(context.Background(), first)
	if err != nil || second.HasNext() || len(second.Records) != 1 || second.Records[0].MD5 != other || len(loader.urls) != 2 {
		t.Fatalf("second page %+v, requests %v, error %v", second, loader.urls, err)
	}
	detail, err := session.Details(context.Background(), first.Records[0])
	if err != nil || len(detail.ISBNs) != 1 || detail.ISBNs[0] != "9780306406157" || detail.Authors != "An Author" {
		t.Fatalf("selected detail %+v, error %v", detail, err)
	}
	if len(loader.urls) != 3 || !strings.HasSuffix(loader.urls[2], "/md5/"+hash) {
		t.Fatalf("unexpected detail requests %v", loader.urls)
	}
}

func TestBrowseRejectsNextLinkThatChangesFacets(t *testing.T) {
	t.Parallel()
	for _, next := range []string{
		"/search?q=books&content=book_nonfiction&content=book_fiction&content=book_unknown&ext=epub&page=2",
		"/search?q=books&content=book_nonfiction&content=book_fiction&content=book_unknown&ext=pdf&lang=en&page=2",
	} {
		loader := &fakePageLoader{responses: []loaderResponse{{html: searchPaginationHTML(1, next)}}}
		session := BrowseSession{baseURL: "annas-archive.test", loader: loader, timeout: time.Second}
		_, err := session.Search(context.Background(), "books", []string{"epub"}, []string{"en"})
		if err == nil || !strings.Contains(err.Error(), "filter") || len(loader.urls) != 1 {
			t.Fatalf("accepted filtered link %s: %v, requests %v", next, err, loader.urls)
		}
	}
}
