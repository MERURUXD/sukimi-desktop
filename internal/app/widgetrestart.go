package app

import (
	"strconv"
	"strings"
	"time"
)

// An update replaces the whole bundle, but WidgetKit keeps the old extension process running. That process maps the
// old executable and resolves its resources in the new bundle, so the widgets turn blank until it exits. At launch,
// stop extension processes that started before the installed extension was written; WidgetKit starts the new one on
// the next reload.

type runningProc struct {
	pid     int
	started time.Time
	exe     string
}

// parseProcs reads ps -axww -o pid=,lstart=,comm=. On macOS comm is the executable's full path, which may hold spaces,
// and lstart is five fields such as "Wed Dec 16 02:00:00 2026" in local time.
func parseProcs(out string) []runningProc {
	var procs []runningProc
	for line := range strings.SplitSeq(out, "\n") {
		f := strings.Fields(line)
		if len(f) < 7 {
			continue
		}
		pid, err := strconv.Atoi(f[0])
		if err != nil {
			continue
		}
		started, err := time.ParseInLocation("Mon Jan 2 15:04:05 2006", strings.Join(f[1:6], " "), time.Local)
		if err != nil {
			continue
		}
		// Keep the path's own spacing: cut after the sixth field instead of joining fields.
		rest := line
		for range 6 {
			rest = strings.TrimLeft(rest, " \t")
			rest = rest[strings.IndexAny(rest, " \t"):]
		}
		procs = append(procs, runningProc{pid: pid, started: started, exe: strings.TrimSpace(rest)})
	}
	return procs
}

// staleExtensions returns the processes of exe that started before exe was last written. lstart has whole seconds,
// so a process started in the same second as the write is kept.
func staleExtensions(procs []runningProc, exe string, written time.Time) []int {
	var pids []int
	for _, p := range procs {
		if p.exe == exe && p.started.Before(written.Truncate(time.Second)) {
			pids = append(pids, p.pid)
		}
	}
	return pids
}

const widgetsExtension = "SukimiWidgets.appex"
