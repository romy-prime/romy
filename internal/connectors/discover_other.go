//go:build !linux

package connectors

func localListeningPorts() []int {
	return nil
}
