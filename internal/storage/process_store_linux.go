//go:build linux

package storage

import (
	"bufio"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// ListenerProcess describes the process bound to a local TCP endpoint and
// the model-store-related environment visible through procfs.
type ListenerProcess struct {
	PID         int               `json:"pid"`
	Executable  string            `json:"executable,omitempty"`
	CommandLine string            `json:"command_line,omitempty"`
	Environment map[string]string `json:"environment,omitempty"`
}

// DiscoverTCPListenerProcess inspects procfs for the process listening on a
// local HTTP endpoint. It does not signal or modify the process. It returns an
// error rather than guessing when listener ownership or environment is hidden.
func DiscoverTCPListenerProcess(procRoot, rawURL string) (ListenerProcess, error) {
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" {
		return ListenerProcess{}, fmt.Errorf("invalid backend URL %q", rawURL)
	}
	_, portText, err := net.SplitHostPort(u.Host)
	if err != nil || portText == "" {
		return ListenerProcess{}, fmt.Errorf("backend URL %q has no valid TCP port", rawURL)
	}
	port, err := strconv.ParseUint(portText, 10, 16)
	if err != nil {
		return ListenerProcess{}, fmt.Errorf("backend URL %q has an invalid TCP port: %w", rawURL, err)
	}

	inodes := map[string]bool{}
	for _, table := range []string{"net/tcp", "net/tcp6"} {
		f, openErr := os.Open(filepath.Join(procRoot, table))
		if openErr != nil {
			continue
		}
		scanner := bufio.NewScanner(f)
		for scanner.Scan() {
			fields := strings.Fields(scanner.Text())
			if len(fields) < 10 || fields[0] == "sl" || fields[3] != "0A" {
				continue
			}
			local := fields[1]
			_, hexPort, ok := strings.Cut(local, ":")
			if !ok || len(hexPort) != 4 {
				continue
			}
			parsed, parseErr := strconv.ParseUint(hexPort, 16, 16)
			if parseErr == nil && parsed == port {
				inodes[fields[9]] = true
			}
		}
		_ = scanner.Err()
		_ = f.Close()
	}
	if len(inodes) == 0 {
		return ListenerProcess{}, fmt.Errorf("no local TCP listener found on port %d", port)
	}

	entries, err := os.ReadDir(procRoot)
	if err != nil {
		return ListenerProcess{}, fmt.Errorf("read procfs process list: %w", err)
	}
	matches := make([]ListenerProcess, 0, 1)
	var permissionErr error
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		pid, parseErr := strconv.Atoi(entry.Name())
		if parseErr != nil || pid <= 0 {
			continue
		}
		fdDir := filepath.Join(procRoot, entry.Name(), "fd")
		fds, readErr := os.ReadDir(fdDir)
		if readErr != nil {
			if os.IsPermission(readErr) {
				permissionErr = readErr
			}
			continue
		}
		ownsListener := false
		for _, fd := range fds {
			link, linkErr := os.Readlink(filepath.Join(fdDir, fd.Name()))
			if linkErr != nil {
				continue
			}
			if strings.HasPrefix(link, "socket:[") && strings.HasSuffix(link, "]") && inodes[strings.TrimSuffix(strings.TrimPrefix(link, "socket:["), "]")] {
				ownsListener = true
				break
			}
		}
		if !ownsListener {
			continue
		}
		base := filepath.Join(procRoot, entry.Name())
		cmdData, cmdErr := os.ReadFile(filepath.Join(base, "cmdline"))
		if cmdErr != nil {
			continue
		}
		cmdline := strings.ReplaceAll(strings.TrimSpace(strings.ReplaceAll(string(cmdData), "\x00", " ")), "  ", " ")
		if !strings.Contains(strings.ToLower(cmdline), "ollama") {
			continue
		}
		exe, _ := os.Readlink(filepath.Join(base, "exe"))
		envData, envErr := os.ReadFile(filepath.Join(base, "environ"))
		if envErr != nil {
			if os.IsPermission(envErr) {
				permissionErr = envErr
			}
			continue
		}
		environment := make(map[string]string)
		for _, item := range strings.Split(string(envData), "\x00") {
			key, value, ok := strings.Cut(item, "=")
			if ok && (key == "OLLAMA_MODELS" || key == "HOME") {
				environment[key] = value
			}
		}
		matches = append(matches, ListenerProcess{PID: pid, Executable: exe, CommandLine: cmdline, Environment: environment})
	}
	if len(matches) == 1 {
		return matches[0], nil
	}
	if len(matches) > 1 {
		return ListenerProcess{}, fmt.Errorf("multiple Ollama processes own listener port %d", port)
	}
	if permissionErr != nil {
		return ListenerProcess{}, fmt.Errorf("cannot inspect process environment for listener port %d: %w", port, permissionErr)
	}
	return ListenerProcess{}, fmt.Errorf("could not identify the Ollama process listening on port %d", port)
}
