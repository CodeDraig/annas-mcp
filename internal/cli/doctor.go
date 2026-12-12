package cli

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/iosifache/annas-mcp/internal/env"
	"github.com/iosifache/annas-mcp/internal/mirror"
	"github.com/spf13/cobra"
)

type publicSearchDiagnostic struct {
	Host         string `json:"host,omitempty"`
	FinalHost    string `json:"final_host,omitempty"`
	Status       string `json:"status"`
	HTTPStatus   int    `json:"http_status,omitempty"`
	Verification string `json:"browser_verification"`
	Detail       string `json:"detail,omitempty"`
}

type fastDownloadDiagnostic struct {
	Host   string `json:"host,omitempty"`
	Status string `json:"status"`
	Detail string `json:"detail,omitempty"`
}

type doctorData struct {
	PublicSearch publicSearchDiagnostic `json:"public_search"`
	FastDownload fastDownloadDiagnostic `json:"fast_download"`
}

func newDoctorCommand(timeout *time.Duration, human *bool) *cobra.Command {
	return &cobra.Command{
		Use:   "doctor",
		Short: "Check public search, browser verification, and fast-download configuration",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			data := collectDiagnostics(cmd.Context(), *timeout)
			if *human {
				search := data.PublicSearch
				fmt.Fprintf(cmd.OutOrStdout(), "Public search %s\n", diagnosticLine(search.Host, search.Status, search.Detail))
				if search.FinalHost != "" && search.FinalHost != search.Host {
					fmt.Fprintf(cmd.OutOrStdout(), "Public search redirected to %s\n", terminalText(search.FinalHost))
				}
				fmt.Fprintf(cmd.OutOrStdout(), "Browser verification %s\n", search.Verification)
				fast := data.FastDownload
				fmt.Fprintf(cmd.OutOrStdout(), "Fast-download configuration %s\n", diagnosticLine(fast.Host, fast.Status, fast.Detail))
			} else if err := writeJSON(cmd.OutOrStdout(), response[doctorData]{Operation: "doctor", Data: data}); err != nil {
				return err
			}
			if data.PublicSearch.Status == "unavailable" {
				if err := cmd.Context().Err(); err != nil {
					return err
				}
				return errors.New("public search unavailable")
			}
			return nil
		},
	}
}

func collectDiagnostics(ctx context.Context, timeout time.Duration) doctorData {
	data := doctorData{PublicSearch: diagnosePublicSearch(ctx, timeout)}
	host, err := env.CheckFastDownloadConfiguration()
	data.FastDownload = fastDownloadDiagnostic{Host: host, Status: "configured"}
	if err != nil {
		data.FastDownload.Status = "configuration-required"
		data.FastDownload.Detail = err.Error()
	}
	return data
}

func diagnosePublicSearch(ctx context.Context, timeout time.Duration) publicSearchDiagnostic {
	data := publicSearchDiagnostic{Status: "unavailable", Verification: "unknown"}
	host, err := env.GetAnnasBaseURL(ctx, timeout)
	if err != nil {
		data.Detail = err.Error()
		return data
	}
	data.Host = host
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	probe, err := mirror.NewResolver(nil, "", nil).ProbeSearch(ctx, host)
	data.HTTPStatus, data.FinalHost = probe.HTTPStatus, probe.FinalHost
	switch {
	case err != nil:
		data.Detail = err.Error()
	case probe.VerificationRequired:
		data.Status = "verification-required"
		data.Verification = "required"
		data.Detail = "Chrome or Chromium and a graphical display are required"
	default:
		data.Status = "reachable"
		data.Verification = "not-required"
	}
	return data
}

func diagnosticLine(host, status, detail string) string {
	if host != "" {
		status += " (" + host + ")"
	}
	if detail != "" {
		status += " — " + detail
	}
	return terminalText(status)
}
