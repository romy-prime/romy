//go:build !linux

package storage

import "fmt"

type ListenerProcess struct {
	PID         int               `json:"pid"`
	Executable  string            `json:"executable,omitempty"`
	CommandLine string            `json:"command_line,omitempty"`
	Environment map[string]string `json:"environment,omitempty"`
}

func DiscoverTCPListenerProcess(_, rawURL string) (ListenerProcess, error) {
	return ListenerProcess{}, fmt.Errorf("process environment discovery for %q is not supported on this operating system", rawURL)
}
