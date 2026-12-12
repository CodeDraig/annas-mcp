# Anna's Archive CLI

A command-line tool for searching and downloading books and articles from [Anna's Archive](https://annas-archive.gl), with an optional repository-scoped Codex skill and automatic mirror selection through [SLUM](https://open-slum.org/).

> [!NOTE]
> This tool can retrieve permissively licensed and public-domain documents. It does not authorize acquisition of copyrighted material. Respect authors' rights and applicable law.

> [!WARNING]
> See [Mirror Selection](#mirror-selection) if Anna's Archive links are unavailable.

## Requirements

Search works without configuration. When a mirror presents DDoS-Guard browser
verification, search also requires an installed Chrome or Chromium browser and
a graphical desktop where the verification window can open.

Downloads require:

- [Anna's Archive JSON API access](https://annas-archive.gl/donate)
- An [Anna's Archive API key](https://annas-archive.gl/faq#api)
- A complete per-user configuration file containing the API key, an absolute
  download directory, a trusted mirror hostname, and the automatic-discovery
  setting

## Install

Download `annas-cli` from the [GitHub Releases page](https://github.com/iosifache/annas-mcp/releases), or build it from source:

```bash
go build -o annas-cli ./cmd/annas-cli
```

## Use with Codex

The repository contains the `$annas-archive` skill under `.agents/skills`. Launch Codex from this repository and invoke the skill explicitly, or ask to search or download a book or article from Anna's Archive. The skill uses `annas-cli` from `PATH` when installed and falls back to `go run ./cmd/annas-cli` in the source checkout.

The skill is repository-scoped and is not included in release archives.

## Configuration

The CLI reads configuration only from `annas-cli/.env` inside the user
configuration directory returned by the operating system. On Linux this is:

```text
$XDG_CONFIG_HOME/annas-cli/.env
```

or `$HOME/.config/annas-cli/.env` when `XDG_CONFIG_HOME` is unset. The CLI does
not read `ANNAS_*` values from the inherited process environment or from an
`.env` file in the invocation directory.

Downloads require all four settings:

```dotenv
ANNAS_SECRET_KEY=replace-with-your-api-key
ANNAS_DOWNLOAD_PATH=/absolute/path/to/downloads
ANNAS_BASE_URL=annas-archive.gl
ANNAS_AUTO_BASE_URL=false
```

- `ANNAS_SECRET_KEY`: Anna's Archive API key used only for downloads.
- `ANNAS_DOWNLOAD_PATH`: Existing absolute directory for downloaded documents. Create it before downloading.
- `ANNAS_BASE_URL`: Trusted mirror hostname used for API-key-authenticated downloads and as the public-request fallback.
- `ANNAS_AUTO_BASE_URL`: `true` to select a reachable mirror through SLUM; `false` to use `ANNAS_BASE_URL`.

Public search and DOI lookup retain only `ANNAS_BASE_URL` and
`ANNAS_AUTO_BASE_URL` from this file; the public configuration path never parses
`ANNAS_SECRET_KEY` or `ANNAS_DOWNLOAD_PATH`. If either public setting is absent,
its built-in default is used. Invalid public settings fail instead of silently
falling back. Downloads still require a complete valid file and report the
expected path when it is missing.

### Mirror Selection

Automatic discovery is opt-in. When `ANNAS_AUTO_BASE_URL=true`, the CLI reads
the current Anna's Archive group from SLUM's FlatMonitor dashboard, ranks
canonical mirrors by status and recent latency, probes ordinary mirrors, and
selects the best candidate for public search, DOI, and SciDB requests. If
discovery fails, it falls back to `ANNAS_BASE_URL`, then the built-in default.
API-key-authenticated fast-download requests never use an automatically
discovered mirror; they require and use the configured `ANNAS_BASE_URL`.
Authenticated API redirects must retain HTTPS and the configured hostname and
port, and omit the `Referer` header. A service redirect to another origin fails;
verify the new host before changing `ANNAS_BASE_URL`. File URLs returned by the
API use a separate request and can follow redirects to download hosts.

### Browser Verification

The CLI tries ordinary HTTP first. If the returned page is specifically a
DDoS-Guard challenge, it opens a visible Chrome or Chromium window and waits for
verification. Chrome starts without `--enable-automation` and uses a selected
nonzero loopback debugging port so these launch options do not set
`navigator.webdriver`. Verification may finish automatically. If prompted,
complete the check in that window and leave the command running; the CLI
captures the verified page and continues normally. Generic HTTP 403 responses
do not launch the browser.

If an existing browser profile remains on DDoS-Guard verification for 45 seconds,
the CLI closes Chrome, archives that profile, and retries once with a fresh
profile. For shorter request timeouts, the challenge wait is capped at half the
remaining request time. The retry shares the original request deadline
and still allows manual verification; it does not trigger another profile reset.
Cancellation, closing Chrome, startup errors, and ordinary HTTP errors do not
reset the profile.
After a request ends, Chrome is given up to two seconds to close gracefully and
finish writing its profile before it is canceled.

Browser state is isolated from the regular browser profile and retained at:

```text
$XDG_CONFIG_HOME/annas-cli/browser-profile
```

or `$HOME/.config/annas-cli/browser-profile` when `XDG_CONFIG_HOME` is unset.
Recovered profiles are preserved beside it under `browser-profile.stale-*/profile`;
the CLI reports the exact archive path and never deletes those archives. Locked
profiles and profile symlinks are not archived automatically.
The directory is private to the user. The CLI never loads `ANNAS_SECRET_KEY`
into this browser profile or sends it during search. If Chrome, a graphical
display, or manual verification is unavailable, the command exits nonzero with
an actionable diagnostic instead of returning an empty result.

### Timeouts

HTTP requests and interactive browser verification default to one hour. The
complete automatic-discovery phase also uses this timeout, with individual mirror
probes capped at ten seconds. The timeout applies separately to discovery and
each subsequent request, rather than to the entire command. Ctrl-C cancels active
requests, discovery, and browser verification; canceled article downloads do not
start a fallback request. Override the timeout with a persistent flag:

```bash
annas-cli --timeout 30m book-search "machine learning"
```

## Output

Scriptable commands emit one JSON object to stdout. Search responses contain arrays even when no results are found:

```json
{"operation":"book-search","data":{"query":"machine learning","books":[]}}
```

Downloads report the exact created path. They stream into a temporary file
beside the destination and publish the complete file only if the destination
is free. Transient connection errors and HTTP 502, 503, and 504 can retry the
resolved file URL up to twice. The link request is made once. Document downloads
reject HTML responses before creating a file. Explicitly requested TXT and HTML
book formats remain allowed. Article downloads also report whether the
fast-download API or SciDB fallback succeeded.

Use `--human` for human-readable output:

```bash
annas-cli --human article-search "10.1038/nature12345"
```

Errors return a nonzero status and write diagnostics to stderr. Browser
verification and download progress also use stderr. The full-screen interface
shows progress and the saved path in the terminal. A direct `browse` search with
a query prints the saved path after its picker closes.

## Commands

Pass DOI identifiers as quoted, unescaped text. The CLI encodes reserved URL
characters such as `#`, `?`, `&`, `+`, and `%` for lookup and fallback downloads.
Do not manually percent-encode the DOI; literal percent sequences remain part of
the identifier. Returned DOI metadata preserves the supplied identifier.

| Operation | Command | Example |
| --- | --- | --- |
| Search for books | `book-search` | `annas-cli book-search "machine learning python"` |
| Download a book by MD5 | `book-download` | `annas-cli book-download 0123456789abcdef0123456789abcdef "my-book.pdf"` |
| Search for articles | `article-search` | `annas-cli article-search "neural networks"` |
| Look up an article by DOI | `article-search` | `annas-cli article-search "10.1038/nature12345"` |
| Download an article by DOI | `article-download` | `annas-cli article-download "10.1038/nature12345"` |
| Download a keyword result by MD5 | `article-download --md5` | `annas-cli article-download --md5 0123456789abcdef0123456789abcdef` |
| Open the terminal UI main menu | `tui` or `browse` | `annas-cli tui` |
| Browse books or papers | `browse books` or `browse articles` | `annas-cli browse books "machine learning" --format epub --language en` |
| Read local download history | `history [md5]` | `annas-cli --human history` |
| Check search and fast-download setup | `doctor` | `annas-cli --human doctor` |

### Terminal UI and selected downloads

Open the main menu without a query:

```bash
annas-cli tui
# Equivalent entry point:
annas-cli browse
```

Choose **Search books**, **Search papers**, **Download history**, or
**Mirror diagnostics** with Up/Down and Enter. The search form accepts the query
inside the terminal UI. For books, Tab moves between the query, formats, and
language codes. Enter submits; Ctrl+U clears a field. Esc cancels the form.
No network request runs just to open the main menu.

The menu stays open between searches and downloads. After saving, the completion
screen shows the path and records the file in history immediately. Enter returns
to the selected results, `h` opens history, and Esc returns to the main menu.
**Resume results** preserves the current page and selection after visiting the
menu. History shows whether files are still present; Enter displays the saved
path, MD5 identifiers, method, and known DOI or ISBN. Diagnostics separates
public search, browser verification, and fast-download configuration. Press `q`
outside a text field to quit.

`browse books` and `browse articles` without a query open their search forms.
For a direct search, run `browse books <query>` or `browse articles <keywords>`.
These direct searches exit after a successful download. Bare `annas-cli` still
shows command help; scriptable search, history, and doctor commands retain their
JSON output.

In results, use Up and Down to select, Left and Right to page,
and Enter to open the selected record. Press `d` in the detail view to see the
generated filename and absolute destination, then `y` to start the download.
Esc goes back or cancels an in-flight request. Book searches accept repeatable
`--format` and `--language` options, and `f` edits the filters inside the picker.
Press `s` or Ctrl+F to edit the query and filters for another search.

For scripts, pass the keyword result’s `hash` to `article-download --md5`. The CLI
uses public record details when available to name the file and find its DOI.
You can supply a known raw DOI with `--doi`. The selected MD5 drives the
fast-download request. A remote fast-download failure can use SciDB when a DOI
is available. When the public detail page is unavailable, the CLI can still use
the MD5, with an MD5-based filename if metadata is missing. Both the picker and
MD5 command use the configured download directory.

### Local history

`history` lists successful saves newest first. Give it an MD5 to see saves for
that record. Entries live under `annas-cli/history` in the user configuration
directory. Each entry records the exact path, delivery method, timestamp,
Anna’s record MD5, the saved file’s MD5, and the DOI or ISBN when available.
The `present` field reports whether the recorded path currently resolves to a
regular file. A SciDB copy with a different MD5 is labeled as a DOI copy in
the picker.

### Mirror diagnostics

`doctor` reports public search reachability, browser verification, and
fast-download configuration. Automatic mirror discovery can choose a different
public host from the configured fast-download host. The command checks search
over public HTTP and validates fast-download settings locally. A browser
challenge appears as `verification-required`. Unavailable public search returns
a nonzero exit status with the report still on stdout.

### Search pages

Book and keyword article searches fetch one page by default. Use `--pages` to
request up to that many pages, or `--page` to start later in the results:

```bash
annas-cli book-search "machine learning" --pages 3
annas-cli book-search "machine learning" --page 4 --pages 2
annas-cli article-search "neural networks" --pages 3

# Fetch all available pages, or all remaining pages starting at page 4
annas-cli book-search "machine learning" --all-pages
annas-cli article-search "neural networks" --page 4 --all-pages
```

The second example requests pages 4 and 5 when the site provides both. The CLI
follows the site's next-page control and stops early when no next page is
available or a page contains no results. Results are combined into the existing
JSON result array, with duplicate hashes removed while preserving their first
occurrence. Each page uses the configured request timeout, and Ctrl-C cancels
the remaining requests. A page failure returns an error identifying that page;
it does not emit a partial success object.

`--page` must be between 1 and 100, matching the current site's page limit, and
`--pages` must be positive. `--all-pages` fetches every available page from the
starting page through the site's last page, within that same 100-page limit.
It cannot be combined with `--pages`. Pagination applies to keyword searches;
DOI lookups remain single-article operations. Book searches use the site's current fiction,
nonfiction, and unknown-type book categories. Keyword article searches use the
journals index. These replace the obsolete `book_any` and `journal` filters,
which returned partial matches without primary result pages.

## Tag maintenance

Run `bash scripts/manage-tag.sh recreate` from the repository root to replace the
version tag with a lightweight tag at the current commit. The script records the
old local and remote object IDs, then publishes one replacement guarded by the
exact remote ID. Rejected pushes preserve the local tag and do not delete the
remote tag. A concurrent remote edit causes the lease to fail. After publication,
the local tag is updated only if it still matches its original value.

If publication succeeds but the local tag changes concurrently, the script reports
the published commit and preserves the local edit for manual reconciliation.
After an ambiguous network failure, inspect the remote tag before retrying.
Run `bash scripts/manage-tag_test.sh` for disposable local-remote regression tests.
