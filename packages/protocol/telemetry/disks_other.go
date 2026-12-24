//go:build !darwin && !linux && !windows

package telemetry

import "github.com/antu58/paico/packages/protocol"

func localDisks() []protocol.Disk { return nil }
