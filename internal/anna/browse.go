package anna

import (
	"context"
	"fmt"
	"io"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/iosifache/annas-mcp/internal/env"
	"github.com/iosifache/annas-mcp/internal/logger"
	"github.com/iosifache/annas-mcp/internal/mirror"
	"github.com/iosifache/annas-mcp/internal/webpage"
)

type BrowsePage struct {
	Number  int
	Records []Record
	nextURL string
}

func (p BrowsePage) HasNext() bool { return p.nextURL != "" }

type BrowseSession struct {
	baseURL  string
	articles bool
	loader   pageLoader
	timeout  time.Duration
}

func NewBrowseSession(ctx context.Context, timeout time.Duration, articles bool, progress io.Writer) (*BrowseSession, error) {
	return newBrowseSession(ctx, timeout, articles, webpage.NewLoader(progress))
}

func newBrowseSession(ctx context.Context, timeout time.Duration, articles bool, loader pageLoader) (*BrowseSession, error) {
	baseURL, err := env.GetAnnasBaseURL(ctx, timeout)
	if err != nil {
		return nil, fmt.Errorf("resolve public mirror: %w", err)
	}
	return &BrowseSession{baseURL: baseURL, articles: articles, loader: loader, timeout: timeout}, nil
}

func (s *BrowseSession) Search(ctx context.Context, query string, formats, languages []string) (BrowsePage, error) {
	filters := mirror.BookSearchFilters()
	if s.articles {
		filters = url.Values{"index": {"journals"}}
	} else {
		filters["ext"] = browseFacetValues(formats)
		filters["lang"] = browseFacetValues(languages)
	}
	return s.loadPage(ctx, searchStartURL(s.baseURL, query, filters, 1), 1)
}

func browseFacetValues(values []string) []string {
	normalized := make([]string, 0, len(values))
	for _, value := range values {
		if value = strings.ToLower(strings.TrimSpace(value)); value != "" && !slices.Contains(normalized, value) {
			normalized = append(normalized, value)
		}
	}
	return normalized
}

func (s *BrowseSession) Next(ctx context.Context, current BrowsePage) (BrowsePage, error) {
	if !current.HasNext() {
		return BrowsePage{}, fmt.Errorf("search has no page after %d", current.Number)
	}
	return s.loadPage(ctx, current.nextURL, current.Number+1)
}

func (s *BrowseSession) loadPage(ctx context.Context, address string, number int) (BrowsePage, error) {
	html, document, err := loadSearchPage(ctx, s.loader, address, number, s.timeout)
	if err != nil {
		return BrowsePage{}, err
	}
	page := BrowsePage{Number: number}
	if number < maxSearchPage {
		page.nextURL, err = nextSearchPage(document, address, number)
		if err != nil {
			return BrowsePage{}, fmt.Errorf("search page %d: %w", number, err)
		}
	}
	l := logger.GetLogger()
	if s.articles {
		papers, _, err := parseArticleSearchHTML(html, s.baseURL, l)
		if err != nil {
			return BrowsePage{}, err
		}
		for _, paper := range papers {
			page.Records = append(page.Records, paper.Record())
		}
	} else {
		books, _, err := parseBookSearchHTML(html, s.baseURL, l)
		if err != nil {
			return BrowsePage{}, err
		}
		for _, book := range books {
			page.Records = append(page.Records, book.Record())
		}
	}
	return page, nil
}
