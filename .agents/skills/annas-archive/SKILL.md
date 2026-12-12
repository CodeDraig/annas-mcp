---
name: annas-archive
description: Search Anna's Archive for books or articles and download explicitly requested results through the local annas-cli executable. Use when a user asks to find, look up, or download a book, paper, article, DOI, author, title, or topic from Anna's Archive.
---

# Anna's Archive

Use `annas-cli` as the only execution interface. Consume its default JSON output; do not scrape human-readable output.

## Resolve the CLI

1. Run `annas-cli` from `PATH` when available.
2. Otherwise, resolve the repository root and run `go run ./cmd/annas-cli` from that root.
3. Stop and report the missing executable if neither path exists. Do not install global software implicitly.

Append `--timeout <duration>` only when the user requests a different timeout. Use `--human` only when the user explicitly wants terminal-oriented presentation.

## Search

- Search for books with `annas-cli book-search "<query>"`.
- Search for articles or look up a DOI with `annas-cli article-search "<query-or-doi>"`.
- If the CLI reports that browser verification is required, tell the user a dedicated visible Chrome window has opened and wait for them to complete the check. Keep the command running. If no graphical display or browser is available, report the CLI diagnostic instead of substituting another scraper.
- Read books from `data.books` and articles from `data.articles` in the response envelope.
- Treat an empty array as a successful search with no results. Treat a nonzero exit status as a failure and report the stderr diagnostic instead of claiming no results.
- Present relevant metadata and retain the returned hash or DOI when the user may request a follow-up download.
- For a user working directly in a terminal, `annas-cli tui` or `annas-cli browse`
  opens the main menu without a query. It includes book and paper search forms,
  history, and diagnostics, and remains open after a download. `browse books`
  or `browse articles` opens the corresponding search form; supplying a query
  opens results directly and exits after a successful download. The picker
  provides record details and destination confirmation. Use the JSON search
  commands for agent-driven searches.

Browser verification uses an isolated persistent profile under the user's `annas-cli` configuration directory. It never receives `ANNAS_SECRET_KEY`; do not copy the key into browser arguments, URLs, or prompts.

## Download

Download only when the user explicitly requests a document. Do not infer download permission from a search request.

1. Let `annas-cli` validate its fixed per-user `annas-cli/.env` configuration file. Do not inspect, print, or source the file yourself.
2. Download a selected book with `annas-cli book-download "<hash>" "<filename.ext>"`.
3. Download an article found by keyword with `annas-cli article-download --md5 "<hash>"`.
   Pass a known raw DOI with `--doi "<doi>"` when available. For a DOI lookup,
   use `annas-cli article-download "<doi>"`.
4. If configuration validation fails, report the CLI diagnostic, including the expected file path, without requesting or displaying secret values.
5. Report the exact path from `data.path`. For article downloads, also report `data.method` as `fast-download` or `scidb`.

Never echo, log, or include `ANNAS_SECRET_KEY` in the response. Inherited `ANNAS_*` variables and invocation-directory `.env` files are intentionally ignored. Preserve the user's requested title and format when constructing a book filename, and do not invent a hash or DOI.

## History and diagnostics

- Use `annas-cli history` or `annas-cli history "<hash>"` to read local save
  records from `data.entries`. Check `present` before referring to a path as
  available. Compare `anna_md5` and `file_md5` when identifying a specific scan.
- Use `annas-cli doctor` for mirror problems. Read `data.public_search` and
  `data.fast_download` independently. The command emits this JSON even when
  public search is unavailable. `configured` reports local fast-download setup.
