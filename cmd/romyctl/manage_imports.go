package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"
	"text/tabwriter"
	"time"
)

func ownershipCommand(c *apiClient, args []string, jsonOutput bool) error {
	if len(args) == 0 {
		return errors.New("usage: romyctl ownership list|verify|attest <backend-id>")
	}
	switch args[0] {
	case "list":
		if len(args) != 1 {
			return errors.New("usage: romyctl ownership list")
		}
		var resp struct {
			OK        bool `json:"ok"`
			Ownership struct {
				ManagedRoots []string `json:"managed_roots"`
				Runtimes     []struct {
					BackendID          string `json:"backend_id"`
					Provider           string `json:"provider"`
					Management         string `json:"management"`
					Status             string `json:"status"`
					StoreWithinManaged bool   `json:"store_within_managed"`
					Detail             string `json:"detail"`
				} `json:"runtimes"`
				Records []struct {
					ID                string `json:"id"`
					ResourceKind      string `json:"resource_kind"`
					Provider          string `json:"provider"`
					OriginKind        string `json:"origin_kind"`
					SourceDisposition string `json:"source_disposition"`
					TargetPath        string `json:"target_path"`
					VerifiedAt        string `json:"verified_at"`
				} `json:"records"`
			} `json:"ownership"`
		}
		if err := c.get("/api/v1/ownership", &resp); err != nil {
			return err
		}
		if jsonOutput {
			return printValue(resp.Ownership, true)
		}
		w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "BACKEND\tPROVIDER\tMANAGEMENT\tOWNERSHIP STATUS\tDETAIL")
		for _, rt := range resp.Ownership.Runtimes {
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", rt.BackendID, rt.Provider, rt.Management, rt.Status, rt.Detail)
		}
		_ = w.Flush()
		if len(resp.Ownership.Records) > 0 {
			fmt.Println()
			w2 := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
			fmt.Fprintln(w2, "RECORD\tKIND\tPROVIDER\tORIGIN\tDISPOSITION\tTARGET")
			for _, rec := range resp.Ownership.Records {
				fmt.Fprintf(w2, "%s\t%s\t%s\t%s\t%s\t%s\n", rec.ID, rec.ResourceKind, rec.Provider, rec.OriginKind, rec.SourceDisposition, rec.TargetPath)
			}
			return w2.Flush()
		}
		return nil

	case "verify":
		if len(args) != 1 {
			return errors.New("usage: romyctl ownership verify")
		}
		var resp struct {
			OK           bool `json:"ok"`
			Verification struct {
				Verified   int `json:"verified"`
				Failed     int `json:"failed"`
				Unattested int `json:"legacy_unattested"`
				Results    []struct {
					RecordID     string `json:"record_id"`
					ResourceKind string `json:"resource_kind"`
					Status       string `json:"status"`
					TargetPath   string `json:"target_path"`
					Detail       string `json:"detail"`
				} `json:"results"`
			} `json:"verification"`
		}
		if err := c.postWithTimeout("/api/v1/ownership/verify", map[string]any{}, &resp, 5*time.Minute); err != nil {
			return err
		}
		if jsonOutput {
			return printValue(resp.Verification, true)
		}
		fmt.Printf("Verified: %d  Failed: %d  Legacy unattested runtimes: %d\n",
			resp.Verification.Verified, resp.Verification.Failed, resp.Verification.Unattested)
		w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "RECORD\tKIND\tSTATUS\tTARGET\tDETAIL")
		for _, r := range resp.Verification.Results {
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", r.RecordID, r.ResourceKind, r.Status, r.TargetPath, r.Detail)
		}
		return w.Flush()

	case "attest":
		if len(args) != 2 || strings.TrimSpace(args[1]) == "" {
			return errors.New("usage: romyctl ownership attest <backend-id>")
		}
		var resp map[string]any
		path := "/api/v1/ownership/runtimes/" + url.PathEscape(args[1]) + "/attest"
		if err := c.post(path, map[string]any{}, &resp); err != nil {
			return err
		}
		return printValue(resp, true)

	default:
		return fmt.Errorf("unknown ownership command %q; expected list, verify, or attest", args[0])
	}
}

func importCommand(c *apiClient, args []string, jsonOutput bool) error {
	if len(args) == 0 {
		return errors.New("usage: romyctl import list|preview|model|remove-source|decline|restore")
	}
	switch args[0] {
	case "list":
		if len(args) != 1 {
			return errors.New("usage: romyctl import list")
		}
		var resp struct {
			OK      bool `json:"ok"`
			Imports []struct {
				ID              string `json:"id"`
				Provider        string `json:"provider"`
				Format          string `json:"format"`
				Status          string `json:"status"`
				SourcePath      string `json:"source_path"`
				DestinationPath string `json:"destination_path"`
				Message         string `json:"message"`
			} `json:"imports"`
		}
		if err := c.get("/api/v1/manage/imports", &resp); err != nil {
			return err
		}
		if jsonOutput {
			return printValue(resp.Imports, true)
		}
		w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "ID\tPROVIDER\tFORMAT\tSTATUS\tDESTINATION\tSOURCE")
		for _, imp := range resp.Imports {
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", imp.ID, imp.Provider, imp.Format, imp.Status, imp.DestinationPath, imp.SourcePath)
		}
		return w.Flush()

	case "preview":
		fs := flag.NewFlagSet("import preview", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		source := fs.String("source", "", "local model file path")
		provider := fs.String("provider", "", "target provider (llama.cpp or comfyui)")
		subdir := fs.String("subdir", "", "optional relative subdirectory")
		name := fs.String("name", "", "optional destination filename")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if fs.NArg() != 0 || strings.TrimSpace(*source) == "" {
			return errors.New("usage: romyctl import preview --source <file> [--provider llama.cpp|comfyui] [--subdir <rel>] [--name <file>]")
		}
		var resp map[string]any
		body := map[string]any{
			"source_path":      *source,
			"provider":         *provider,
			"target_subdir":    *subdir,
			"destination_name": *name,
		}
		if err := c.post("/api/v1/manage/imports/preview", body, &resp); err != nil {
			return err
		}
		return printValue(resp, true)

	case "model":
		fs := flag.NewFlagSet("import model", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		source := fs.String("source", "", "local model file path")
		provider := fs.String("provider", "", "target provider (llama.cpp or comfyui)")
		subdir := fs.String("subdir", "", "optional relative subdirectory")
		name := fs.String("name", "", "optional destination filename")
		yes := fs.Bool("yes", false, "explicitly approve copying into Romy's managed store")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if fs.NArg() != 0 || strings.TrimSpace(*source) == "" {
			return errors.New("usage: romyctl import model --source <file> [--provider llama.cpp|comfyui] [--subdir <rel>] [--name <file>] --yes")
		}
		if !*yes {
			return errors.New("explicit --yes approval is required to import a local model into Romy's managed storage")
		}
		var resp map[string]any
		body := map[string]any{
			"source_path":      *source,
			"provider":         *provider,
			"target_subdir":    *subdir,
			"destination_name": *name,
			"approved":         true,
		}
		if err := c.post("/api/v1/manage/imports", body, &resp); err != nil {
			return err
		}
		return printValue(resp, true)

	case "remove-source":
		fs := flag.NewFlagSet("import remove-source", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		id := fs.String("id", "", "verified import ID")
		confirmSource := fs.String("confirm-source", "", "exact original source path to confirm removal")
		yes := fs.Bool("yes", false, "explicitly approve removing the verified original file")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if fs.NArg() != 0 || strings.TrimSpace(*id) == "" || strings.TrimSpace(*confirmSource) == "" {
			return errors.New("usage: romyctl import remove-source --id <import-id> --confirm-source <path> --yes")
		}
		if !*yes {
			return errors.New("explicit --yes approval is required to remove the original file after verified copy")
		}
		var resp map[string]any
		path := "/api/v1/manage/imports/" + url.PathEscape(*id) + "/remove-source"
		body := map[string]any{
			"approved":            true,
			"confirm_source_path": *confirmSource,
		}
		if err := c.postWithTimeout(path, body, &resp, 5*time.Minute); err != nil {
			return err
		}
		return printValue(resp, true)

	case "decline":
		fs := flag.NewFlagSet("import decline", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		candidate := fs.String("candidate", "", "discovered candidate ID")
		kind := fs.String("kind", "", "candidate kind")
		label := fs.String("label", "", "candidate label")
		reason := fs.String("reason", "", "optional reason")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if fs.NArg() != 0 || strings.TrimSpace(*candidate) == "" {
			return errors.New("usage: romyctl import decline --candidate <id> [--kind <kind>] [--label <label>] [--reason <text>]")
		}
		var resp map[string]any
		body := map[string]any{
			"candidate_id": *candidate,
			"kind":         *kind,
			"label":        *label,
			"reason":       *reason,
		}
		if err := c.post("/api/v1/manage/imports/decline", body, &resp); err != nil {
			return err
		}
		return printValue(resp, true)

	case "restore":
		if len(args) != 2 || strings.TrimSpace(args[1]) == "" {
			return errors.New("usage: romyctl import restore <candidate-id>")
		}
		var resp map[string]any
		path := "/api/v1/manage/imports/decline/" + url.PathEscape(args[1])
		if err := c.delete(path, &resp); err != nil {
			return err
		}
		return printValue(resp, true)

	default:
		return fmt.Errorf("unknown import command %q; expected list, preview, model, remove-source, decline, or restore", args[0])
	}
}
