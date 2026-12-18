//go:build e2e

package app

import (
	"log"

	// Include automation only in e2e builds to measure frame times in a real window; omit it from release builds.
	_ "github.com/egoist/mygo/plugins/automation"
)

// Log frame timings to microsecond precision so they can be aligned with action-script intervals.
func init() { log.SetFlags(log.LstdFlags | log.Lmicroseconds) }
