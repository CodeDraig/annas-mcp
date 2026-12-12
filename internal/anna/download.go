package anna

import (
	"bufio"
	"context"
	"crypto/md5"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/iosifache/annas-mcp/internal/env"
	"github.com/iosifache/annas-mcp/internal/logger"
	"github.com/iosifache/annas-mcp/internal/publish"
	"go.uber.org/zap"
)

var unsafeFilenameChars = regexp.MustCompile(`[<>:"/\\|?*\x00-\x1f]`)

type fastDownloadResponse struct {
	DownloadURL string `json:"download_url"`
	Error       string `json:"error"`
}

const (
	MethodFastDownload = "fast-download"
	MethodSciDB        = "scidb"
)

type SavedFile struct {
	Path   string
	MD5    string
	Method string
}

// Progress receives bytes written and the expected length, or -1 if unknown.
type Progress func(written, total int64)

func sanitizeFilename(filename string) string {
	safe := unsafeFilenameChars.ReplaceAllString(strings.ToValidUTF8(filename, "_"), "_")
	safe = strings.ReplaceAll(safe, "..", "_")
	safe = filepath.Base(safe)
	if len(safe) > 200 {
		safe = safe[:200]
		for !utf8.ValidString(safe) {
			safe = safe[:len(safe)-1]
		}
	}
	return safe
}

func checkDownloadDestination(filePath string) error {
	_, err := os.Lstat(filePath)
	if err == nil {
		return fmt.Errorf("destination already exists: %s: %w", filePath, os.ErrExist)
	}
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return fmt.Errorf("check destination: %w", err)
}

func persistDownload(ctx context.Context, filePath string, body io.Reader, length int64, progress Progress) (SavedFile, error) {
	if err := ctx.Err(); err != nil {
		return SavedFile{}, err
	}
	if err := checkDownloadDestination(filePath); err != nil {
		return SavedFile{}, err
	}

	var suffix [16]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return SavedFile{}, fmt.Errorf("name temporary download: %w", err)
	}
	staged := filepath.Join(filepath.Dir(filePath), ".annas-"+hex.EncodeToString(suffix[:])+".part")
	out, err := os.OpenFile(staged, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o666)
	if err != nil {
		return SavedFile{}, fmt.Errorf("create temporary download: %w", err)
	}
	defer func() {
		out.Close()
		if err := os.Remove(staged); err != nil && !errors.Is(err, os.ErrNotExist) {
			logger.GetLogger().Warn("Failed to remove temporary download", zap.Error(err))
		}
	}()

	digest := md5.New() // Anna's record identifier is an MD5 of the payload.
	writer := &downloadWriter{Writer: io.MultiWriter(out, digest), total: length, progress: progress}
	written, err := io.Copy(writer, downloadReader{body})
	if ctx.Err() != nil {
		return SavedFile{}, ctx.Err()
	}
	if err != nil {
		return SavedFile{}, fmt.Errorf("failed to write file (wrote %d bytes): %w", written, err)
	}
	if length >= 0 && written != length {
		return SavedFile{}, remoteDownloadError{fmt.Errorf("received %d of %d bytes", written, length)}
	}
	if err := out.Sync(); err != nil {
		return SavedFile{}, fmt.Errorf("failed to sync file to disk: %w", err)
	}
	if err := out.Close(); err != nil {
		return SavedFile{}, fmt.Errorf("close temporary download: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return SavedFile{}, err
	}
	if err := publish.File(staged, filePath); err != nil {
		if errors.Is(err, os.ErrExist) {
			return SavedFile{}, fmt.Errorf("destination already exists: %s: %w", filePath, err)
		}
		return SavedFile{}, fmt.Errorf("publish download to %s: %w", filePath, err)
	}

	if progress != nil && writer.reported != written {
		progress(written, length)
	}
	return SavedFile{Path: filePath, MD5: hex.EncodeToString(digest.Sum(nil))}, nil
}

type downloadWriter struct {
	io.Writer
	progress Progress
	total    int64
	written  int64
	reported int64
	last     time.Time
}

func (w *downloadWriter) Write(data []byte) (int, error) {
	n, err := w.Writer.Write(data)
	w.written += int64(n)
	if w.progress != nil && n > 0 && time.Since(w.last) >= 200*time.Millisecond {
		w.progress(w.written, w.total)
		w.reported, w.last = w.written, time.Now()
	}
	return n, err
}

// A source read error can justify another source for an article. A destination
// write error must be returned to the user without trying a different source.
type remoteDownloadError struct{ error }

func (e remoteDownloadError) Unwrap() error { return e.error }

type downloadReader struct{ io.Reader }

func (r downloadReader) Read(data []byte) (int, error) {
	n, err := r.Reader.Read(data)
	if err != nil && !errors.Is(err, io.EOF) {
		return n, remoteDownloadError{err}
	}
	return n, err
}

func bookDownloadPath(folderPath string, book *Book) string {
	safeTitle := sanitizeFilename(book.Title)
	if safeTitle == "" {
		safeTitle = "untitled"
	}
	format := strings.ToLower(book.Format)
	if format == "" {
		format = "bin"
	}
	return filepath.Join(folderPath, safeTitle+"."+format)
}

func paperDownloadPath(folderPath string, paper *Paper, header http.Header) string {
	ext := ".pdf"
	if contentDisposition := header.Get("Content-Disposition"); contentDisposition != "" {
		if _, params, err := mime.ParseMediaType(contentDisposition); err == nil {
			if filename, ok := params["filename"]; ok {
				if candidate := filepath.Ext(filename); candidate != "" {
					ext = candidate
				}
			}
		}
	} else if contentType := header.Get("Content-Type"); contentType != "" {
		exts, _ := mime.ExtensionsByType(contentType)
		if len(exts) > 0 {
			ext = exts[0]
		}
	}

	name := paper.Title
	if name == "" {
		name = paper.DOI
	}
	safeName := sanitizeFilename(name)
	if safeName == "" {
		safeName = "paper"
	}
	return filepath.Join(folderPath, safeName+ext)
}

func authenticatedDownloadClient(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		// Go otherwise includes the key-bearing API URL in Referer.
		req.Header.Del("Referer")
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		origin := via[0].URL
		if req.URL.Scheme != "https" || !strings.EqualFold(req.URL.Host, origin.Host) || req.URL.User != nil {
			return errors.New("authenticated redirect leaves the configured HTTPS origin")
		}
		return nil
	}}
}

func (b *Book) Download(ctx context.Context, cfg *env.Env, timeout time.Duration, progress Progress) (SavedFile, error) {
	return downloadFast(ctx, cfg, b.Hash, bookDownloadPath(cfg.DownloadPath, b), b.Format, timeout, progress)
}

func downloadFast(ctx context.Context, cfg *env.Env, hash, path, format string, timeout time.Duration, progress Progress) (SavedFile, error) {
	if err := checkDownloadDestination(path); err != nil {
		return SavedFile{}, err
	}
	fileURL, err := resolveFastDownload(ctx, cfg, hash, timeout)
	if err != nil {
		if ctx.Err() != nil {
			return SavedFile{}, ctx.Err()
		}
		return SavedFile{}, remoteDownloadError{err}
	}
	return downloadFile(ctx, fileURL, MethodFastDownload, format, timeout, progress, func(http.Header) string { return path })
}

func resolveFastDownload(ctx context.Context, cfg *env.Env, hash string, timeout time.Duration) (string, error) {
	apiURL := url.URL{
		Scheme: "https",
		Host:   cfg.AnnasBaseURL,
		Path:   "/dyn/api/fast_download.json",
		RawQuery: url.Values{
			"md5": {hash},
			"key": {cfg.SecretKey},
		}.Encode(),
	}
	resp, err := downloadRequest(ctx, authenticatedDownloadClient(timeout), apiURL.String())
	if err != nil {
		return "", errors.New("failed to fetch download URL")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("fast-download API returned HTTP %d", resp.StatusCode)
	}

	var apiResp fastDownloadResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&apiResp); err != nil {
		return "", errors.New("failed to decode fast-download API response")
	}
	if apiResp.DownloadURL == "" {
		if apiResp.Error != "" {
			return "", errors.New("fast-download API declined the link request")
		}
		return "", errors.New("API returned empty download URL")
	}
	return apiResp.DownloadURL, nil
}

func (p *Paper) Download(ctx context.Context, cfg *env.Env, timeout time.Duration, progress Progress) (SavedFile, error) {
	fastPath := bookDownloadPath(cfg.DownloadPath, &Book{Title: p.Title, Format: "pdf"})
	var fallback func() (SavedFile, error)
	if p.DownloadURL != "" {
		fallback = func() (SavedFile, error) {
			return downloadSciDB(ctx, p.DownloadURL, timeout, progress, func(header http.Header) string {
				return paperDownloadPath(cfg.DownloadPath, p, header)
			})
		}
	}
	return downloadArticle(ctx, cfg, p.Hash, fastPath, "pdf", timeout, progress, fallback)
}

func downloadArticle(ctx context.Context, cfg *env.Env, hash, path, format string, timeout time.Duration, progress Progress, fallback func() (SavedFile, error)) (SavedFile, error) {
	if hash == "" {
		if fallback == nil {
			return SavedFile{}, errors.New("no download URL available for this paper")
		}
		return fallback()
	}
	saved, err := downloadFast(ctx, cfg, hash, path, format, timeout, progress)
	if ctx.Err() != nil && err != nil {
		return SavedFile{}, ctx.Err()
	}
	var remote remoteDownloadError
	if fallback == nil || !errors.As(err, &remote) {
		return saved, err
	}
	saved, fallbackErr := fallback()
	if fallbackErr != nil {
		return SavedFile{}, fmt.Errorf("fast download: %w. SciDB: %w", err, fallbackErr)
	}
	return saved, nil
}

func downloadSciDB(ctx context.Context, rawURL string, timeout time.Duration, progress Progress, destination func(http.Header) string) (SavedFile, error) {
	if strings.HasPrefix(rawURL, "/") {
		annasBaseURL, err := env.GetAnnasBaseURL(ctx, timeout)
		if err != nil {
			return SavedFile{}, fmt.Errorf("resolve public mirror for SciDB: %w", err)
		}
		rawURL = "https://" + annasBaseURL + rawURL
	}
	return downloadFile(ctx, rawURL, MethodSciDB, "pdf", timeout, progress, destination)
}

func downloadFile(ctx context.Context, rawURL, method, format string, timeout time.Duration, progress Progress, destination func(http.Header) string) (SavedFile, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return SavedFile{}, remoteDownloadError{errors.New("invalid file URL")}
	}
	if req.URL.Hostname() == "" || (req.URL.Scheme != "http" && req.URL.Scheme != "https") {
		return SavedFile{}, remoteDownloadError{errors.New("invalid file URL")}
	}
	if method == MethodSciDB {
		req.Header.Set("User-Agent", BrowserUserAgent)
	}
	resp, err := openFileResponse(req, &http.Client{Timeout: timeout})
	if err != nil {
		if ctx.Err() != nil {
			return SavedFile{}, ctx.Err()
		}
		return SavedFile{}, remoteDownloadError{err}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return SavedFile{}, remoteDownloadError{fmt.Errorf("file request returned HTTP %d", resp.StatusCode)}
	}

	body, err := validateDownloadBody(resp, format)
	if err != nil {
		if ctx.Err() != nil {
			return SavedFile{}, ctx.Err()
		}
		return SavedFile{}, remoteDownloadError{err}
	}
	length := resp.ContentLength
	// A response returned by a custom transport may have no length header.
	if length == 0 && resp.Header.Get("Content-Length") == "" {
		length = -1
	}
	saved, err := persistDownload(ctx, destination(resp.Header), body, length, progress)
	if err != nil {
		return SavedFile{}, err
	}
	saved.Method = method
	return saved, nil
}

func openFileResponse(req *http.Request, client *http.Client) (*http.Response, error) {
	ctx := req.Context()
	var failure error
	for attempt := 0; attempt < 3; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		response, err := client.Do(req.Clone(ctx))
		if err == nil {
			switch response.StatusCode {
			case http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
				response.Body.Close()
				failure = fmt.Errorf("file request returned HTTP %d", response.StatusCode)
			default:
				return response, nil
			}
		} else {
			failure = errors.New("file request failed")
			if !retryableFileRequest(err) {
				return nil, failure
			}
		}
		if attempt < 2 {
			timer := time.NewTimer(250 * time.Millisecond << attempt)
			select {
			case <-timer.C:
			case <-ctx.Done():
				timer.Stop()
				return nil, ctx.Err()
			}
		}
	}
	return nil, failure
}

func retryableFileRequest(err error) bool {
	var requestError *url.Error
	if errors.As(err, &requestError) {
		err = requestError.Err
	}
	var dns *net.DNSError
	if errors.As(err, &dns) && dns.IsNotFound {
		return false
	}
	var networkError net.Error
	return errors.As(err, &networkError) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
}

func downloadRequest(ctx context.Context, client *http.Client, rawURL string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	return client.Do(req)
}

// Peek retains every inspected byte for persistence, without buffering the file.
func validateDownloadBody(response *http.Response, format string) (io.Reader, error) {
	body := bufio.NewReaderSize(response.Body, 4096)
	prefix, err := body.Peek(4096)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("inspect download: %w", err)
	}
	text := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(string(prefix), "\ufeff")))
	contentType, _, _ := mime.ParseMediaType(response.Header.Get("Content-Type"))
	sniffedType, _, _ := mime.ParseMediaType(http.DetectContentType([]byte(text)))
	html := contentType == "text/html" || contentType == "application/xhtml+xml" || sniffedType == "text/html"
	explicitText := strings.EqualFold(format, "txt") || strings.EqualFold(format, "html") || strings.EqualFold(format, "htm")
	if html && !explicitText {
		return nil, errors.New("download returned an HTML page instead of a document")
	}
	return body, nil
}
