package anna

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/PuerkitoBio/goquery"
	"github.com/iosifache/annas-mcp/internal/env"
	"github.com/iosifache/annas-mcp/internal/webpage"
)

type Record struct {
	MD5       string
	Title     string
	Authors   string
	Publisher string
	Journal   string
	Language  string
	Format    string
	Size      string
	DOI       string
	ISBNs     []string
}

func (b *Book) Record() Record {
	return Record{MD5: b.Hash, Title: b.Title, Authors: b.Authors, Publisher: b.Publisher, Language: b.Language, Format: b.Format, Size: b.Size}
}

func (p *Paper) Record() Record {
	return Record{MD5: p.Hash, Title: p.Title, Authors: p.Authors, Journal: p.Journal, Format: p.Format, Size: p.Size, DOI: p.DOI}
}

func CanonicalMD5(hash string) (string, error) {
	hash = strings.TrimSpace(hash)
	if len(hash) != 32 {
		return "", errors.New("MD5 must contain 32 hexadecimal digits")
	}
	if _, err := hex.DecodeString(hash); err != nil {
		return "", errors.New("MD5 must contain 32 hexadecimal digits")
	}
	return strings.ToLower(hash), nil
}

func IsDOI(raw string) bool {
	prefix, suffix, ok := strings.Cut(raw, "/")
	if !ok || !strings.HasPrefix(prefix, "10.") || len(prefix) < 4 || suffix == "" {
		return false
	}
	for _, r := range prefix[3:] {
		if r < '0' || r > '9' {
			return false
		}
	}
	return strings.IndexFunc(suffix, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) < 0
}

func sciDBDownloadURL(doi string) string {
	return (&url.URL{Path: "/scidb", RawQuery: url.Values{"doi": {doi}}.Encode()}).String()
}

// LookupArticleMD5 enriches a single already-selected ID. An HTTP-only lookup
// allows scripted fast download to proceed when public pages need a browser.
func LookupArticleMD5(ctx context.Context, hash string, timeout time.Duration) (Record, error) {
	timeout = min(timeout, 10*time.Second)
	session, err := newBrowseSession(ctx, timeout, true, &webpage.Loader{Client: &http.Client{}})
	if err != nil {
		return Record{}, err
	}
	return session.Details(ctx, Record{MD5: hash})
}

func (s *BrowseSession) Details(ctx context.Context, record Record) (Record, error) {
	hash, err := CanonicalMD5(record.MD5)
	if err != nil {
		return record, err
	}
	record.MD5 = hash
	detailURL := (&url.URL{Scheme: "https", Host: s.baseURL, Path: "/md5/" + hash}).String()
	html, err := s.loader.Load(ctx, detailURL, s.timeout)
	if err != nil {
		return record, fmt.Errorf("load selected record: %w", err)
	}
	document, err := goquery.NewDocumentFromReader(strings.NewReader(html))
	if err != nil {
		return record, fmt.Errorf("parse selected record: %w", err)
	}
	return populateRecord(record, document, s.articles), nil
}

func populateRecord(record Record, document *goquery.Document, article bool) Record {
	var detail Paper
	populatePaperDetails(&detail, document)
	if title := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(document.Find("div.font-semibold.text-2xl").First().Text()), "🔍")); title != "" {
		detail.Title = title
	}
	if detail.Title != "" {
		record.Title = detail.Title
	}
	if detail.Authors != "" {
		record.Authors = detail.Authors
	}
	if article && record.Journal == "" {
		record.Journal = detail.Journal
	}
	if !article && record.Publisher == "" {
		record.Publisher = strings.TrimSpace(document.Find("a[href^='/search'] span.icon-\\[mdi--company\\]").Parent().First().Text())
	}
	meta := document.Find("div.text-gray-800.font-semibold.text-sm").First().Text()
	language, format, size := extractMetaInformation(meta)
	if language != "" {
		record.Language = language
	}
	if format != "" {
		record.Format = format
	}
	if size != "" {
		record.Size = size
	} else if record.Size == "" {
		record.Size = detail.Size
	}

	// The record template renders explicit identifiers inside its code panels.
	document.Find(".js-md5-codes-container [role='tabpanel']").Each(func(_ int, panel *goquery.Selection) {
		row := panel.ChildrenFiltered("div").First()
		label := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(row.Find("strong").First().Text()), ":"))
		row.Find(".whitespace-nowrap > span").Each(func(_ int, node *goquery.Selection) {
			value := strings.TrimSpace(node.Text())
			switch {
			case label == "doi" && record.DOI == "" && IsDOI(value):
				record.DOI = value
			case strings.HasPrefix(label, "isbn"):
				if isbn := normalizeISBN(value); isbn != "" && !slices.Contains(record.ISBNs, isbn) {
					record.ISBNs = append(record.ISBNs, isbn)
				}
			}
		})
	})
	return record
}

var isbnPattern = regexp.MustCompile(`^[0-9]{9}([0-9X]|[0-9]{4})$`)

func normalizeISBN(value string) string {
	value = strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || r == '-' {
			return -1
		}
		return unicode.ToUpper(r)
	}, value)
	if isbnPattern.MatchString(value) {
		return value
	}
	return ""
}

type SelectedDownload struct {
	Record    Record
	FastPath  string
	SciDBPath string
	format    string
}

var safeFormat = regexp.MustCompile(`^[a-z0-9]{1,12}$`)
var windowsDeviceName = regexp.MustCompile(`(?i)^(con|prn|aux|nul|com[1-9¹²³]|lpt[1-9¹²³])(\.|$)`)

func PlanSelectedDownload(folder string, record Record, article bool) (SelectedDownload, error) {
	hash, err := CanonicalMD5(record.MD5)
	if err != nil {
		return SelectedDownload{}, err
	}
	record.MD5 = hash
	format := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(record.Format), "."))
	if !safeFormat.MatchString(format) {
		format = "bin"
		if article {
			format = "pdf"
		}
	}
	title := strings.TrimSpace(record.Title)
	if title == "" {
		title = "book-" + hash
		if article {
			title = "paper-" + hash
		}
	}
	if authors := strings.TrimSpace(record.Authors); authors != "" {
		title += " - " + authors
	}
	name := strings.Trim(sanitizeFilename(title), " .")
	if name == "" {
		name = hash
	}
	if windowsDeviceName.MatchString(name) {
		name = "_" + name
	}

	selection := SelectedDownload{
		Record:   record,
		FastPath: filepath.Join(folder, name+"."+format),
		format:   format,
	}
	if article && IsDOI(record.DOI) {
		selection.SciDBPath = filepath.Join(folder, name+".pdf")
	}
	return selection, nil
}

func (s SelectedDownload) Download(ctx context.Context, cfg *env.Env, timeout time.Duration, progress Progress) (SavedFile, error) {
	if s.SciDBPath == "" {
		return downloadFast(ctx, cfg, s.Record.MD5, s.FastPath, s.format, timeout, progress)
	}
	return downloadArticle(ctx, cfg, s.Record.MD5, s.FastPath, s.format, timeout, progress, func() (SavedFile, error) {
		if err := checkDownloadDestination(s.SciDBPath); err != nil {
			return SavedFile{}, err
		}
		return downloadSciDB(ctx, sciDBDownloadURL(s.Record.DOI), timeout, progress, func(http.Header) string { return s.SciDBPath })
	})
}
