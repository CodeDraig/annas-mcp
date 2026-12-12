package cli

import (
	"fmt"
	"strings"

	"github.com/iosifache/annas-mcp/internal/history"
	"github.com/spf13/cobra"
)

type historyData struct {
	Entries []history.Item `json:"entries"`
}

func newHistoryCommand(human *bool) *cobra.Command {
	return &cobra.Command{
		Use:   "history [md5]",
		Short: "Show locally saved downloads",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var hash string
			if len(args) > 0 {
				hash = args[0]
			}
			items, err := history.List(hash)
			if err != nil {
				return fmt.Errorf("read download history: %w", err)
			}
			out := cmd.OutOrStdout()
			if !*human {
				return writeJSON(out, response[historyData]{Operation: "history", Data: historyData{Entries: items}})
			}
			if len(items) == 0 {
				_, err := fmt.Fprintln(out, "No saved downloads.")
				return err
			}
			for _, item := range items {
				state := "present"
				if !item.Present {
					state = "missing"
				}
				hash := item.AnnaMD5
				if hash == "" {
					hash = item.FileMD5
				}
				if _, err := fmt.Fprintf(out, "%s  %s  %s (%s)\n", terminalText(hash), item.Method, terminalText(item.Path), state); err != nil {
					return err
				}
				if item.DOI != "" {
					fmt.Fprintf(out, "  DOI %s\n", terminalText(item.DOI))
				}
				if len(item.ISBNs) > 0 {
					fmt.Fprintf(out, "  ISBN %s\n", terminalText(strings.Join(item.ISBNs, ", ")))
				}
			}
			return nil
		},
	}
}
