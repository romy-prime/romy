package main

import (
	"errors"
	"flag"
	"fmt"
	"net/url"
	"os"
	"strings"
	"text/tabwriter"
)

type modelStoreSetting struct {
	ID       string `json:"id"`
	Provider string `json:"provider"`
	Label    string `json:"label"`
	Path     string `json:"path"`
	Enabled  bool   `json:"enabled"`
	Managed  bool   `json:"managed"`
	ReadOnly bool   `json:"read_only"`
	Source   string `json:"source,omitempty"`
}

type modelStorageSetting struct {
	Root struct {
		Label   string `json:"label"`
		Path    string `json:"path"`
		Enabled bool   `json:"enabled"`
	} `json:"root"`
	Stores []modelStoreSetting `json:"stores"`
}

func getModelStorage(c *apiClient) (modelStorageSetting, error) {
	var response struct {
		ModelStorage modelStorageSetting `json:"model_storage"`
	}
	if err := c.get("/api/v1/settings/model-storage", &response); err != nil {
		return modelStorageSetting{}, err
	}
	return response.ModelStorage, nil
}

func saveModelStorage(c *apiClient, settings modelStorageSetting, jsonOutput bool) error {
	var out map[string]any
	if err := c.put("/api/v1/settings/model-storage", settings, &out); err != nil {
		return err
	}
	return printValue(out, jsonOutput)
}

func modelStorageCommand(c *apiClient, args []string, jsonOutput bool) error {
	if len(args) == 0 || args[0] == "show" {
		var out map[string]any
		if err := c.get("/api/v1/settings/model-storage", &out); err != nil {
			return err
		}
		return printValue(out, jsonOutput)
	}
	switch args[0] {
	case "discover":
		var out map[string]any
		if err := c.get("/api/v1/settings/model-storage/discovery", &out); err != nil {
			return err
		}
		return printValue(out, jsonOutput)
	case "diagnostics":
		var out map[string]any
		if err := c.get("/api/v1/settings/model-storage/diagnostics", &out); err != nil {
			return err
		}
		return printValue(out, jsonOutput)
	case "set-root":
		fs := flag.NewFlagSet("model-storage set-root", flag.ContinueOnError)
		fs.SetOutput(os.Stderr)
		path := fs.String("path", "", "new top-level model storage root")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if fs.NArg() != 0 || strings.TrimSpace(*path) == "" {
			return errors.New("usage: romyctl model-storage set-root --path <directory>")
		}
		settings, err := getModelStorage(c)
		if err != nil {
			return err
		}
		settings.Root.Path = *path
		for i := range settings.Stores {
			if settings.Stores[i].Managed {
				settings.Stores[i].Path = ""
				settings.Stores[i].Source = "managed"
			}
		}
		return saveModelStorage(c, settings, jsonOutput)
	case "add-store":
		fs := flag.NewFlagSet("model-storage add-store", flag.ContinueOnError)
		fs.SetOutput(os.Stderr)
		id := fs.String("id", "", "unique store id")
		provider := fs.String("provider", "", "provider id, for example ollama or comfyui")
		label := fs.String("label", "", "display label")
		path := fs.String("path", "", "provider-native model store path; omit to derive beneath the root")
		managed := fs.Bool("managed", true, "derive this store path beneath the configured model root")
		readOnly := fs.Bool("read-only", false, "register an existing external store without allowing writes")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if fs.NArg() != 0 || *id == "" || *provider == "" {
			return errors.New("usage: romyctl model-storage add-store --id <id> --provider <provider> [--path <directory>] [--managed=true|false] [--read-only]")
		}
		settings, err := getModelStorage(c)
		if err != nil {
			return err
		}
		settings.Stores = append(settings.Stores, modelStoreSetting{
			ID: *id, Provider: *provider, Label: *label, Path: *path, Enabled: true,
			Managed: *managed && *path == "", ReadOnly: *readOnly,
			Source: map[bool]string{true: "managed", false: "user-configured"}[*managed && *path == ""],
		})
		return saveModelStorage(c, settings, jsonOutput)
	case "remove-store":
		if len(args) != 2 {
			return errors.New("usage: romyctl model-storage remove-store <store-id>")
		}
		var out map[string]any
		if err := c.delete("/api/v1/settings/model-storage/stores/"+url.PathEscape(args[1]), &out); err != nil {
			return err
		}
		return printValue(out, jsonOutput)
	case "prepare":
		fs := flag.NewFlagSet("model-storage prepare", flag.ContinueOnError)
		fs.SetOutput(os.Stderr)
		approved := fs.Bool("yes", false, "approve creating configured storage directories")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if fs.NArg() != 0 {
			return errors.New("usage: romyctl model-storage prepare --yes")
		}
		if !*approved {
			return errors.New("directory creation changes the filesystem; inspect model-storage diagnostics first, then repeat with --yes")
		}
		var out map[string]any
		if err := c.post("/api/v1/settings/model-storage/prepare", map[string]any{"approved": true}, &out); err != nil {
			return err
		}
		return printValue(out, jsonOutput)
	default:
		return fmt.Errorf("unknown model-storage command %q", args[0])
	}
}

func providersCommand(c *apiClient, args []string, jsonOutput bool) error {
	if len(args) > 1 || (len(args) == 1 && args[0] != "list") {
		return errors.New("usage: romyctl providers list")
	}
	var response struct {
		Providers []struct {
			ID           string   `json:"id"`
			Name         string   `json:"name"`
			Status       string   `json:"status"`
			Modalities   []string `json:"modalities"`
			Operations   []string `json:"operations"`
			ModelFormats []string `json:"model_formats"`
		} `json:"providers"`
	}
	if err := c.get("/api/v1/providers", &response); err != nil {
		return err
	}
	if jsonOutput {
		return printValue(response.Providers, true)
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "PROVIDER\tNAME\tSTATUS\tMODALITIES\tOPERATIONS")
	for _, p := range response.Providers {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", p.ID, p.Name, p.Status, strings.Join(p.Modalities, ","), strings.Join(p.Operations, ","))
	}
	return w.Flush()
}

func modelCatalogueCommand(c *apiClient, jsonOutput bool) error {
	var response struct {
		Summary   string `json:"summary"`
		Catalogue struct {
			Entries []struct {
				ID        string `json:"id"`
				Name      string `json:"name"`
				Family    string `json:"family"`
				Artifacts []struct {
					Provider      string   `json:"provider"`
					Providers     []string `json:"providers"`
					Format        string   `json:"format"`
					Digest        string   `json:"digest"`
					SizeBytes     int64    `json:"size_bytes"`
					Installations []struct {
						Provider  string `json:"provider"`
						BackendID string `json:"backend_id"`
						ModelID   string `json:"model_id"`
					} `json:"installations"`
				} `json:"artifacts"`
			} `json:"entries"`
			Errors []struct {
				BackendID string `json:"backend_id"`
				Error     string `json:"error"`
			} `json:"errors"`
		} `json:"catalogue"`
	}
	if err := c.get("/api/v1/models/catalog", &response); err != nil {
		return err
	}
	if jsonOutput {
		return printValue(response, true)
	}
	fmt.Println(response.Summary)
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "MODEL\tFORMAT\tSIZE\tPROVIDER\tEXECUTION TARGETS\tDIGEST")
	for _, entry := range response.Catalogue.Entries {
		for _, artifact := range entry.Artifacts {
			backends := make([]string, 0, len(artifact.Installations))
			for _, installation := range artifact.Installations {
				backends = append(backends, installation.Provider+":"+installation.BackendID)
			}
			providerLabel := strings.Join(artifact.Providers, ",")
			if providerLabel == "" {
				providerLabel = artifact.Provider
			}
			digest := artifact.Digest
			if len(digest) > 12 {
				digest = digest[:12]
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", entry.Name, artifact.Format, formatBytes(artifact.SizeBytes), providerLabel, strings.Join(backends, ","), digest)
		}
	}
	if err := w.Flush(); err != nil {
		return err
	}
	for _, item := range response.Catalogue.Errors {
		fmt.Fprintf(os.Stdout, "Inventory warning: %s: %s\n", item.BackendID, item.Error)
	}
	return nil
}
