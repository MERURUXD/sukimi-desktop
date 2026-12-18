package app

import (
	"context"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// restartStaleWidgets runs once at launch on macOS, off the UI thread.
func restartStaleWidgets(reload func(kind string)) {
	bundle, err := installedBundle()
	if err != nil {
		return
	}
	exe := filepath.Join(bundle, "Contents", "PlugIns", widgetsExtension, "Contents", "MacOS", strings.TrimSuffix(widgetsExtension, ".appex"))
	info, err := os.Stat(exe)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "ps", "-axww", "-o", "pid=,lstart=,comm=").Output()
	if err != nil {
		log.Printf("Could not list processes to check the widget extension: %v", err)
		return
	}
	pids := staleExtensions(parseProcs(string(out)), exe, info.ModTime())
	if len(pids) == 0 {
		return
	}
	for _, pid := range pids {
		if err := syscall.Kill(pid, syscall.SIGTERM); err != nil {
			log.Printf("Could not stop the outdated widget extension: %v", err)
		}
	}
	log.Printf("Stopped %d outdated widget extension process(es) after an update", len(pids))
	if reload != nil {
		time.Sleep(time.Second)
		for _, k := range widgetKinds {
			reload(string(k))
		}
	}
}
