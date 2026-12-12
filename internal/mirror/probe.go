package mirror

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"

	"github.com/PuerkitoBio/goquery"
	"github.com/iosifache/annas-mcp/internal/webpage"
)

func BookSearchFilters() url.Values {
	return url.Values{"content": {"book_nonfiction", "book_fiction", "book_unknown"}}
}

type SearchProbe struct {
	HTTPStatus           int
	FinalHost            string
	VerificationRequired bool
}

// ProbeSearch uses the same public search route as the CLI. It does not invoke
// the browser loader, even if the response asks for browser verification.
func (r *Resolver) ProbeSearch(ctx context.Context, baseURL string) (SearchProbe, error) {
	ctx, cancel := context.WithTimeout(ctx, defaultProbeTimeout)
	defer cancel()

	query := BookSearchFilters()
	query.Set("q", "test")
	u := url.URL{Scheme: "https", Host: NormalizeBaseURL(baseURL), Path: "/search", RawQuery: query.Encode()}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return SearchProbe{}, err
	}
	req.Header.Set("User-Agent", browserUserAgent)
	response, err := r.client.Do(req)
	if err != nil {
		return SearchProbe{}, err
	}
	defer response.Body.Close()

	result := SearchProbe{HTTPStatus: response.StatusCode}
	if response.Request != nil && response.Request.URL != nil {
		result.FinalHost = response.Request.URL.Host
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, 256<<10))
	if err != nil {
		return result, fmt.Errorf("read search response: %w", err)
	}
	result.VerificationRequired = webpage.RequiresVerification(req.URL, response.Request, string(body))
	if result.VerificationRequired {
		return result, nil
	}
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return result, fmt.Errorf("public search returned HTTP %d", response.StatusCode)
	}
	document, err := goquery.NewDocumentFromReader(bytes.NewReader(body))
	if err != nil {
		return result, fmt.Errorf("parse search response: %w", err)
	}
	if document.Find("form.js-search-form").Length() == 0 {
		return result, errors.New("response did not contain Anna's search form")
	}
	return result, nil
}
