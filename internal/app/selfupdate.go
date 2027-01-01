package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/MERURUXD/sukimi-desktop/locales"
	"github.com/egoist/mygo/ui"
)

// buildChannel is set with -ldflags -X by the Dev Build workflow. A build without a channel only tracks Dev after
// the user picks it, so local and future Stable builds never switch channels on their own.
var buildChannel = ""

// errNoDevBuild reports a feed without a manifest for this platform, as before the first Dev Build publishes one.
var errNoDevBuild = errors.New("the Dev feed has no update for this platform")

const (
	updateChannelDev = "dev"
	updateChannelOff = "off"
)

// Background checks start a little after launch and repeat while the app runs.
var (
	updateFirstCheck = 30 * time.Second
	updateEvery      = 6 * time.Hour
)

// updateFeed is the in-app updater: MyGo's signed Dev feed in builds made with updates, nil elsewhere.
type updateFeed interface {
	// Enabled reports whether this build can replace itself where it is installed.
	Enabled() bool
	// Check returns a newer build, or nil when this one is current.
	Check(ctx context.Context) (updateOffer, error)
}

type updateOffer interface {
	Version() string
	Notes() string
	// Install downloads and verifies the update, then leaves it to take effect at the next launch.
	Install(ctx context.Context, progress func(done, total int64)) error
}

type selfUpdatePhase uint8

const (
	updIdle selfUpdatePhase = iota
	updChecking
	updCurrent
	updAvailable
	updDownloading
	updReady
	updFailed
)

type selfUpdate struct {
	phase       selfUpdatePhase
	offer       updateOffer
	done, total int64
	err         error
	refresh     bool // Check the rolling Dev feed before using this offer again.
	cancel      context.CancelFunc
	running     bool   // An Install goroutine has not reported back yet.
	notified    string // The last version announced by a background check.
	next        wallTimer
	cancelCheck context.CancelFunc
}

func (c *config) updateChannel() string {
	switch c.UpdateChannel {
	case updateChannelDev, updateChannelOff:
		return c.UpdateChannel
	}
	if buildChannel == updateChannelDev {
		return updateChannelDev
	}
	return updateChannelOff
}

func (c *config) updateAutoCheck() bool { return c.UpdateAutoCheck != "off" }

func (a *app) updater() *selfUpdate {
	if a.selfUpdate == nil {
		a.selfUpdate = &selfUpdate{}
	}
	return a.selfUpdate
}

// devUpdates reports whether About offers in-app Dev updates instead of the Stable release page.
func (a *app) devUpdates() bool {
	return a.updatesSupported() && a.cfg.updateChannel() == updateChannelDev
}

func (a *app) updatesSupported() bool {
	return a.shell.updates != nil && a.shell.updates.Enabled()
}

func (a *app) setUpdateChannel(v string) {
	u := a.updater()
	// A menu opened during a retry check can still be open when the
	// download starts. Its selection must not hide Cancel or Restart.
	if u.phase == updDownloading || u.phase == updReady || a.cfg.updateChannel() == v {
		return
	}
	a.cfg.UpdateChannel = v
	a.saveConfig()
	u.stopCheck()
	u.phase, u.offer, u.err, u.refresh = updIdle, nil, nil, false
	a.scheduleUpdateCheck(updateFirstCheck)
}

func (a *app) setUpdateAutoCheck(on bool) {
	a.cfg.UpdateAutoCheck = ""
	if !on {
		a.cfg.UpdateAutoCheck = "off"
	}
	a.saveConfig()
	a.scheduleUpdateCheck(updateFirstCheck)
}

// startUpdates runs once the window is up: it reports a rolled back update and schedules background checks.
func (a *app) startUpdates() {
	if a.shell.rolledBack != nil {
		if v := a.shell.rolledBack(); v != "" {
			a.fail(a.messages().UpdateRolledBack(displayVersion(v)))
		}
	}
	a.scheduleUpdateCheck(updateFirstCheck)
}

func (a *app) scheduleUpdateCheck(after time.Duration) {
	u := a.updater()
	if !a.devUpdates() || !a.cfg.updateAutoCheck() || a.quitting != quitRunning {
		u.next.stop()
		return
	}
	u.next.schedule(a, after, a.backgroundUpdateCheck)
}

func (a *app) resumeUpdateCheck() {
	u := a.selfUpdate
	if u == nil || u.next.due.IsZero() || !a.devUpdates() || !a.cfg.updateAutoCheck() || a.quitting != quitRunning {
		return
	}
	now := a.wallNow()
	if !now.Before(u.next.due) {
		a.backgroundUpdateCheck()
		return
	}
	a.scheduleUpdateCheck(u.next.remaining(now))
}

func (a *app) stopUpdates() {
	if u := a.selfUpdate; u != nil {
		u.next.stop()
		u.stopCheck()
		if u.cancel != nil {
			u.cancel()
		}
	}
}

func (a *app) backgroundUpdateCheck() {
	a.scheduleUpdateCheck(updateEvery)
	switch a.updater().phase {
	case updIdle, updCurrent, updAvailable, updFailed:
		a.checkDevUpdate(true)
	}
}

// sayUpdateFound announces a new build with a way to the page that installs it.
func (a *app) sayUpdateFound() {
	m := a.messages()
	a.toast(ui.Toast{ID: m.UpdateFound(), Title: m.UpdateFound(), Action: m.UpdateShow(), Timeout: undoLife, OnAction: func() {
		if a.screen == screenMain {
			a.section, a.settingsTab, a.settingsPage = sectionSettings, "about", ""
		}
	}})
}

func (u *selfUpdate) stopCheck() {
	if u.cancelCheck != nil {
		u.cancelCheck()
		u.cancelCheck = nil
	}
}

// checkDevUpdate asks the Dev feed for a newer build. A background check never interrupts: it only updates About and,
// outside the reader, announces each new build once.
func (a *app) checkDevUpdate(background bool) {
	a.checkDevOffer(background, "")
}

// A retry may fetch a new archive for the requested build. Show a different
// build's notes and wait for the user to choose it before downloading.
func (a *app) checkDevOffer(background bool, requested string) {
	u := a.updater()
	if a.quitting != quitRunning || !a.devUpdates() || u.phase == updChecking || u.phase == updDownloading || u.phase == updReady {
		return
	}
	prev := u.phase
	u.phase, u.err = updChecking, nil
	touch()
	feed := a.shell.updates
	check, stop := context.WithCancel(context.Background())
	u.cancelCheck = stop
	go func() {
		ctx, cancel := context.WithTimeout(check, 30*time.Second)
		offer, err := feed.Check(ctx)
		cancel()
		a.post(func() {
			if check.Err() != nil {
				return
			}
			u.stopCheck()
			if u.phase != updChecking {
				return
			}
			switch {
			case err != nil:
				log.Printf("Update check failed: %v", err)
				if background && prev == updAvailable {
					u.phase = updAvailable // Keep the offer found earlier.
					return
				}
				msg := locales.Messages.SettingsUpdateErrorCheck
				if errors.Is(err, errNoDevBuild) {
					msg = locales.Messages.SettingsUpdateErrorUnpublished
				}
				u.phase, u.offer, u.err = updFailed, nil, catalogErrorWithCause{catalogError(msg), err}
			case offer == nil:
				u.phase, u.offer = updCurrent, nil
			default:
				u.phase, u.offer, u.refresh = updAvailable, offer, false
				if requested != "" && offer.Version() == requested {
					a.installDevUpdate()
					return
				}
				if background && u.notified != offer.Version() && a.screen != screenReader {
					u.notified = offer.Version()
					a.sayUpdateFound()
				}
			}
		})
	}()
}

func (a *app) installDevUpdate() {
	u := a.updater()
	if u.offer == nil || u.running || a.quitting != quitRunning || (u.phase != updAvailable && u.phase != updFailed) {
		return
	}
	// Publishing a new Dev build removes the previous build's archive.
	if u.refresh {
		a.checkDevOffer(false, u.offer.Version())
		return
	}
	offer := u.offer
	ctx, cancel := context.WithCancel(context.Background())
	u.phase, u.err, u.cancel, u.running = updDownloading, nil, cancel, true
	u.done, u.total = 0, 0
	touch()
	go func() {
		var last time.Time
		err := offer.Install(ctx, func(done, total int64) {
			if now := time.Now(); now.Sub(last) >= 100*time.Millisecond || done >= total {
				last = now
				a.post(func() {
					if u.phase == updDownloading {
						u.done, u.total = done, total
					}
				})
			}
		})
		a.post(func() {
			// Cancel is still available while this callback is queued. A
			// successful install is staged even if Cancel came during signing.
			canceled := err != nil && ctx.Err() != nil
			cancel()
			u.running, u.cancel = false, nil
			switch {
			case canceled:
				u.phase, u.refresh = updAvailable, true
			case err != nil:
				log.Printf("Update install failed: %v", err)
				u.phase = updFailed
				var re *resignError
				if errors.As(err, &re) {
					u.err = re
				} else {
					u.refresh = true
					u.err = catalogErrorWithCause{catalogError(locales.Messages.SettingsUpdateErrorInstall), err}
				}
			default:
				u.phase = updReady
			}
			a.settleQuit()
		})
	}()
}

func (a *app) cancelDevUpdate() {
	if u := a.selfUpdate; u != nil && u.cancel != nil {
		u.cancel()
	}
}

func (a *app) retryDevUpdate() {
	u := a.updater()
	if u.phase != updFailed {
		return
	}
	if u.offer != nil {
		a.installDevUpdate()
		return
	}
	a.checkDevUpdate(false)
}

// restartToUpdate relaunches into the installed update after the usual quit flush (reading progress, embedded Shiki).
func (a *app) restartToUpdate() {
	if a.updater().phase != updReady || a.shell.relaunch == nil {
		return
	}
	a.relaunchOnQuit = true
	a.shell.relaunch()
}

// updateBusy keeps quitting from finishing while Install is still unwinding after its cancellation.
func (a *app) updateBusy() bool { return a.selfUpdate != nil && a.selfUpdate.running }

func (a *app) devUpdateHint(m locales.Messages) string {
	u := a.updater()
	switch u.phase {
	case updChecking:
		return m.SettingsAboutUpdateChecking()
	case updCurrent:
		return m.SettingsUpdateDevCurrent()
	case updAvailable:
		return m.SettingsUpdateDevAvailable()
	case updDownloading:
		if u.total > 0 && u.done >= u.total {
			return m.SettingsUpdateVerifying()
		}
		if u.total > 0 {
			return m.SettingsUpdateDownloading(fmt.Sprintf("%d%%", u.done*100/u.total))
		}
		return m.SettingsUpdateDownloading("0%")
	case updReady:
		return m.SettingsUpdateReady()
	case updFailed:
		return settingsErrorMessage(m, u.err)
	}
	return ""
}

func (a *app) devUpdateProgress() float32 {
	u := a.updater()
	if u.phase != updDownloading || u.total <= 0 {
		return -1
	}
	if u.done >= u.total {
		return -1 // Verifying and signing have no measurable progress.
	}
	return float32(u.done) / float32(u.total)
}

func (a *app) devUpdateNotes() string {
	u := a.updater()
	if u.offer == nil || u.phase == updChecking {
		return ""
	}
	return u.offer.Notes()
}

func (a *app) runningVersion() string {
	if a.shell.version != nil {
		if v := a.shell.version(); v != "" {
			return v
		}
	}
	return appVersion
}

func (a *app) aboutVersion(m locales.Messages) string {
	return m.SettingsAboutVersion(displayVersion(a.runningVersion()))
}

// displayVersion shows a Dev build as its release line, "0.1.1-dev.193" as "0.1.1 Dev": the build number only tells
// builds apart, and the updater already compares them.
func displayVersion(v string) string {
	core, pre, ok := strings.Cut(v, "-")
	if !ok {
		return v
	}
	if pre == "dev" || strings.HasPrefix(pre, "dev.") {
		return core + " Dev"
	}
	return v
}
