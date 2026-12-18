package app

import (
	"testing"
	"time"
)

func TestStaleWidgetExtensionsAfterUpdate(t *testing.T) {
	exe := "/Applications/My Apps/Sukimi.app/Contents/PlugIns/SukimiWidgets.appex/Contents/MacOS/SukimiWidgets"
	out := "  1123 Wed Dec 16 02:00:01 2026     " + exe + "\n" +
		"  2200 Fri Dec 18 21:17:21 2026     " + exe + "\n" +
		"  3300 Fri Dec 18 21:30:00 2026     " + exe + "\n" +
		"  4400 Wed Dec 16 02:00:01 2026     /Users/x/build/Sukimi.app/Contents/PlugIns/SukimiWidgets.appex/Contents/MacOS/SukimiWidgets\n" +
		"garbage line\n"
	procs := parseProcs(out)
	if len(procs) != 4 || procs[0].exe != exe {
		t.Fatalf("parsed %+v", procs)
	}
	written := time.Date(2026, 12, 18, 21, 17, 21, 500_000_000, time.Local)
	got := staleExtensions(procs, exe, written)
	if len(got) != 1 || got[0] != 1123 {
		t.Fatalf("stale = %v; want only the process started before the update, of this bundle", got)
	}
}
