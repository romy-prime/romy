package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"romy/internal/provision"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	switch os.Args[1] {
	case "inspect":
		fs := flag.NewFlagSet("inspect", flag.ExitOnError)
		asJSON := fs.Bool("json", false, "output JSON")
		_ = fs.Parse(os.Args[2:])
		rep := provision.Inspect(ctx)
		if *asJSON {
			printJSON(rep)
			return
		}
		fmt.Printf("Installed: %v | User: %v | /etc/romycore.conf: %v | Service active: %v | Core healthy: %v\n",
			rep.Installed, rep.UserExists, rep.ConfBaseExists, rep.ServiceActive, rep.CoreHealthy)
		fmt.Printf("Host RAM: %d MiB | Recommended volatile working-memory tier: %d MiB\n",
			rep.HostRAMMB, rep.RecommendedMemoryTierMB)
		fmt.Printf("Block devices discovered: %d\n", len(rep.Devices))
		for _, d := range rep.Devices {
			status := "SELECTABLE"
			if !d.Selectable {
				status = "BLOCKED (" + d.RejectReason + ")"
			}
			fmt.Printf("  %-16s type=%-4s class=%-3s fs=%-6s mount=%-16s %s\n",
				d.Path, d.Type, d.MediaClass, d.FSType, d.MountPoint, status)
		}

	case "validate":
		fs := flag.NewFlagSet("validate", flag.ExitOnError)
		planPath := fs.String("plan", "", "path to provision plan JSON")
		asJSON := fs.Bool("json", false, "output JSON")
		_ = fs.Parse(os.Args[2:])
		if strings.TrimSpace(*planPath) == "" {
			fmt.Fprintln(os.Stderr, "error: --plan <file.json> is required")
			os.Exit(2)
		}
		plan, err := readPlan(*planPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			os.Exit(1)
		}
		insp := provision.Inspect(ctx)
		val := provision.ValidatePlan(plan, insp.Devices, insp.HostRAMMB)
		if *asJSON {
			printJSON(val)
		} else {
			fmt.Printf("Valid: %v\n", val.Valid)
			for _, e := range val.Errors {
				fmt.Printf("ERROR: %s\n", e)
			}
			for _, w := range val.Warnings {
				fmt.Printf("WARN:  %s\n", w)
			}
			for _, a := range val.Actions {
				fmt.Printf("ACTION: %s\n", a)
			}
		}
		if !val.Valid {
			os.Exit(1)
		}

	case "apply":
		fs := flag.NewFlagSet("apply", flag.ExitOnError)
		planPath := fs.String("plan", "", "path to provision plan JSON")
		approved := fs.Bool("approved", false, "explicit authorization to apply system changes")
		asJSON := fs.Bool("json", false, "output JSON")
		_ = fs.Parse(os.Args[2:])
		if strings.TrimSpace(*planPath) == "" {
			fmt.Fprintln(os.Stderr, "error: --plan <file.json> is required")
			os.Exit(2)
		}
		plan, err := readPlan(*planPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			os.Exit(1)
		}
		rep := provision.Apply(ctx, plan, *approved)
		if *asJSON {
			printJSON(rep)
		} else {
			fmt.Printf("Success: %v | Verified: %v\n", rep.Success, rep.Verified)
			for _, s := range rep.Steps {
				fmt.Printf("  [%s] %s: %s\n", strings.ToUpper(s.Status), s.Name, s.Message)
			}
			for _, v := range rep.Verifications {
				mark := "PASS"
				if !v.Passed {
					mark = "FAIL"
				}
				fmt.Printf("  VERIFY [%s] %s: %s\n", mark, v.Check, v.Message)
			}
			if rep.Error != "" {
				fmt.Fprintf(os.Stderr, "ERROR: %s\n", rep.Error)
			}
		}
		if !rep.Success || !rep.Verified {
			os.Exit(1)
		}

	case "wg-sync":
		fs := flag.NewFlagSet("wg-sync", flag.ExitOnError)
		stagingDir := fs.String("staging-dir", provision.DefaultWireGuardStagingDir, "staging directory for split-tunnel WireGuard configs")
		targetDir := fs.String("target-dir", provision.DefaultWireGuardTargetDir, "target /etc/wireguard directory")
		connectAll := fs.Bool("connect-all", false, "ensure every installed Romy-managed romy-wgN config is up")
		asJSON := fs.Bool("json", false, "output JSON")
		_ = fs.Parse(os.Args[2:])
		rep := provision.SyncWireGuard(ctx, provision.SyncWireGuardOptions{
			StagingDir: *stagingDir,
			TargetDir:  *targetDir,
			ConnectAll: *connectAll,
		})
		if *asJSON {
			printJSON(rep)
		} else {
			fmt.Println(rep.Message)
			for _, e := range rep.Errors {
				fmt.Fprintf(os.Stderr, "ERROR: %s\n", e)
			}
		}
		if !rep.OK {
			os.Exit(1)
		}

	default:
		usage()
		os.Exit(2)
	}
}

func readPlan(path string) (provision.ProvisionPlan, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return provision.ProvisionPlan{}, err
	}
	var plan provision.ProvisionPlan
	if err := json.Unmarshal(b, &plan); err != nil {
		return provision.ProvisionPlan{}, fmt.Errorf("parse plan JSON: %w", err)
	}
	return plan, nil
}

func printJSON(v any) {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

func usage() {
	fmt.Fprintln(os.Stderr, `Usage:
  romy-provision inspect [--json]
  romy-provision validate --plan <file.json> [--json]
  romy-provision apply --plan <file.json> --approved [--json]
  romy-provision wg-sync [--staging-dir <dir>] [--target-dir <dir>] [--connect-all] [--json]`)
}
