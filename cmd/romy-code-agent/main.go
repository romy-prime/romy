package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func safeJoin(root, rel string) (string, error) {
	if strings.TrimSpace(root) == "" {
		return "", fmt.Errorf("workspace_root is required")
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	if evalR, eErr := filepath.EvalSymlinks(absRoot); eErr == nil {
		absRoot = evalR
	}
	cand := filepath.Clean(filepath.Join(absRoot, rel))
	if evalC, eErr := filepath.EvalSymlinks(cand); eErr == nil {
		cand = evalC
	} else if evalP, pErr := filepath.EvalSymlinks(filepath.Dir(cand)); pErr == nil {
		cand = filepath.Join(evalP, filepath.Base(cand))
	}
	r, err := filepath.Rel(absRoot, cand)
	if err != nil || r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) || filepath.IsAbs(r) {
		return "", fmt.Errorf("path escapes workspace %q", absRoot)
	}
	return cand, nil
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func main() {
	addr := flag.String("listen", "127.0.0.1:8097", "Loopback bind address for romy-code-agent")
	flag.Parse()

	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		user := os.Getenv("USER")
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "user": user, "pid": os.Getpid()})
	})

	mux.HandleFunc("POST /exec/write", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			WorkspaceRoot string `json:"workspace_root"`
			Path          string `json:"path"`
			Content       string `json:"content"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		target, err := safeJoin(body.WorkspaceRoot, body.Path)
		if err != nil {
			writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		tmp, err := os.CreateTemp(filepath.Dir(target), ".romy-agent-*")
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		tmpName := tmp.Name()
		if _, err := tmp.WriteString(body.Content); err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmpName)
			writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		_ = tmp.Close()
		if err := os.Rename(tmpName, target); err != nil {
			_ = os.Remove(tmpName)
			writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "path": body.Path})
	})

	mux.HandleFunc("POST /exec/cmd", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			WorkspaceRoot string   `json:"workspace_root"`
			Argv          []string `json:"argv"`
			TimeoutSec    int      `json:"timeout_sec"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		if len(body.Argv) == 0 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "argv required"})
			return
		}
		absRoot, err := filepath.Abs(body.WorkspaceRoot)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		info, err := os.Stat(absRoot)
		if err != nil || !info.IsDir() {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "workspace_root not accessible"})
			return
		}
		tSec := body.TimeoutSec
		if tSec <= 0 || tSec > 300 {
			tSec = 90
		}
		ctx, cancel := context.WithTimeout(r.Context(), time.Duration(tSec)*time.Second)
		defer cancel()

		cmd := exec.CommandContext(ctx, body.Argv[0], body.Argv[1:]...)
		cmd.Dir = absRoot
		var out bytes.Buffer
		cmd.Stdout = &out
		cmd.Stderr = &out
		runErr := cmd.Run()
		exitCode := 0
		if runErr != nil {
			if ee, ok := runErr.(*exec.ExitError); ok {
				exitCode = ee.ExitCode()
			} else {
				exitCode = 1
				out.WriteString("\n" + runErr.Error())
			}
		}
		txt := out.String()
		if len(txt) > 64*1024 {
			txt = txt[:64*1024] + "\n...[truncated]"
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"command":   body.Argv,
			"output":    txt,
			"exit_code": exitCode,
			"ok":        exitCode == 0,
		})
	})

	log.Printf("[romy-code-agent] listening on http://%s (user=%s)", *addr, os.Getenv("USER"))
	if err := http.ListenAndServe(*addr, mux); err != nil {
		log.Fatal(err)
	}
}
