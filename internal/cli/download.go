package cli

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode"

	"github.com/iosifache/annas-mcp/internal/anna"
	"github.com/iosifache/annas-mcp/internal/env"
	"github.com/iosifache/annas-mcp/internal/history"
	"github.com/spf13/cobra"
)

func newArticleDownloadCommand(timeout *time.Duration, human *bool, lookupDOI doiLookupOperation, lookupMD5 md5LookupOperation) *cobra.Command {
	var hash, doi string
	cmd := &cobra.Command{
		Use:   "article-download <doi> | --md5 <hash> [--doi <doi>]",
		Short: "Download an article by DOI or by the MD5 returned by search",
		Args: func(cmd *cobra.Command, args []string) error {
			if cmd.Flags().Changed("md5") {
				if err := cobra.NoArgs(cmd, args); err != nil {
					return err
				}
				canonical, err := anna.CanonicalMD5(hash)
				if err != nil {
					return err
				}
				hash = canonical
				if cmd.Flags().Changed("doi") && !anna.IsDOI(doi) {
					return errors.New("--doi requires a raw DOI such as 10.1234/example")
				}
				return nil
			}
			if cmd.Flags().Changed("doi") {
				return errors.New("--doi is used with --md5. Pass a DOI alone for DOI lookup")
			}
			return cobra.ExactArgs(1)(cmd, args)
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := env.GetEnv()
			if err != nil {
				return fmt.Errorf("failed to load configuration: %w", err)
			}
			progress := plainProgress(cmd.ErrOrStderr())
			if hash == "" {
				paper, err := lookupDOI(cmd.Context(), args[0], *timeout)
				if err != nil {
					return fmt.Errorf("DOI lookup failed: %w", err)
				}
				saved, err := paper.Download(cmd.Context(), cfg, *timeout, progress)
				if err != nil {
					return fmt.Errorf("download failed: %w", err)
				}
				return reportSaved(cmd, *human, "article-download", "Article", saved, paper.Record())
			}

			record, err := lookupMD5(cmd.Context(), hash, *timeout)
			if err != nil {
				if cmd.Context().Err() != nil {
					return cmd.Context().Err()
				}
				fmt.Fprintf(cmd.ErrOrStderr(), "Article details unavailable. %s\n", terminalText(err.Error()))
			}
			record.MD5 = hash
			if doi != "" {
				if record.DOI != "" && !strings.EqualFold(doi, record.DOI) {
					return fmt.Errorf("--doi differs from DOI %q on the selected MD5 record", record.DOI)
				}
				record.DOI = doi
			}
			selection, err := anna.PlanSelectedDownload(cfg.DownloadPath, record, true)
			if err != nil {
				return err
			}
			saved, err := selection.Download(cmd.Context(), cfg, *timeout, progress)
			if err != nil {
				return fmt.Errorf("download failed: %w", err)
			}
			return reportSaved(cmd, *human, "article-download", "Article", saved, selection.Record)
		},
	}
	cmd.Flags().StringVar(&hash, "md5", "", "Download the selected Anna MD5")
	cmd.Flags().StringVar(&doi, "doi", "", "Supply the DOI associated with the selected MD5")
	return cmd
}

func reportSaved(cmd *cobra.Command, human bool, operation, noun string, saved anna.SavedFile, record anna.Record) error {
	if err := history.Record(saved, record); err != nil {
		fmt.Fprintf(cmd.ErrOrStderr(), "Saved %s. Could not record download history: %s\n", terminalText(saved.Path), terminalText(err.Error()))
	}
	method := saved.Method
	if operation == "book-download" {
		method = ""
	}
	return renderDownload(cmd.OutOrStdout(), human, operation, noun, saved.Path, method)
}

func plainProgress(w io.Writer) anna.Progress {
	return func(written, total int64) {
		fmt.Fprintln(w, transferProgress(written, total))
	}
}

func transferProgress(written, total int64) string {
	if total > 0 {
		percent := int(100 * float64(written) / float64(total))
		return fmt.Sprintf("Transferred %d / %d bytes (%d%%)", written, total, percent)
	}
	return fmt.Sprintf("Transferred %d bytes", written)
}

func terminalText(value string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, value)
}
