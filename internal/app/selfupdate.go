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
	installErr  bool // err came from Install, so retry downloads again
	cancel      context.CancelFunc
	running     bool   // An Install goroutine has not reported back yet.
	notified    string // The last version announced by a background check.
	timer       *time.Timer
	nextAt      time.Time     // Wall-clock target for the next scheduled background check.
	nextWait    time.Duration // Scheduled wait bound for nextAt when re-arming after clock rollback.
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
	if a.cfg.updateChannel() == v {
		return
	}
	a.cfg.UpdateChannel = v
	a.saveConfig()
	u := a.updater()
	if u.phase != updDownloading && u.phase != updReady {
		u.phase, u.offer, u.err = updIdle, nil, nil
	}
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
	if u.timer != nil {
		u.timer.Stop()
		u.timer = nil
	}
	u.nextAt, u.nextWait = time.Time{}, 0
	if !a.devUpdates() || !a.cfg.updateAutoCheck() || a.quitting != quitRunning {
		return
	}
	if after < 0 {
		after = 0
	}
	u.nextAt = a.wallNow().Add(after)
	u.nextWait = after
	u.timer = time.AfterFunc(after, func() { a.post(a.backgroundUpdateCheck) })
}

func (a *app) resumeUpdateCheck() {
	u := a.selfUpdate
	if u == nil || u.nextAt.IsZero() || !a.devUpdates() || !a.cfg.updateAutoCheck() || a.quitting != quitRunning {
		return
	}
	now := a.wallNow()
	if !now.Before(u.nextAt) {
		a.backgroundUpdateCheck()
		return
	}
	a.scheduleUpdateCheck(min(u.nextAt.Sub(now), u.nextWait))
}

func (a *app) stopUpdates() {
	if u := a.selfUpdate; u != nil {
		if u.timer != nil {
			u.timer.Stop()
			u.timer = nil
		}
		u.nextAt, u.nextWait = time.Time{}, 0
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

// checkDevUpdate asks the Dev feed for a newer build. A background check never interrupts: it only updates About and,
// outside the reader, announces each new build once.
func (a *app) checkDevUpdate(background bool) {
	u := a.updater()
	if !a.devUpdates() || u.phase == updChecking || u.phase == updDownloading || u.phase == updReady {
		return
	}
	prev := u.phase
	u.phase, u.err, u.installErr = updChecking, nil, false
	touch()
	feed := a.shell.updates
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		offer, err := feed.Check(ctx)
		cancel()
		a.post(func() {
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
				u.phase, u.err = updFailed, catalogErrorWithCause{catalogError(msg), err}
			case offer == nil:
				u.phase, u.offer = updCurrent, nil
			default:
				u.phase, u.offer = updAvailable, offer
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
	if u.offer == nil || u.running || a.quitting != quitRunning {
		return
	}
	offer := u.offer
	ctx, cancel := context.WithCancel(context.Background())
	u.phase, u.err, u.installErr, u.cancel, u.running = updDownloading, nil, false, cancel, true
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
		// Signing ignores cancellation, so an install that returns nil is staged even if Cancel came during it.
		canceled := err != nil && ctx.Err() != nil
		cancel()
		a.post(func() {
			u.running, u.cancel = false, nil
			switch {
			case canceled:
				u.phase = updAvailable
			case err != nil:
				log.Printf("Update install failed: %v", err)
				u.phase, u.installErr = updFailed, true
				var re *resignError
				if errors.As(err, &re) {
					u.err = re
				} else {
					u.err = catalogErrorWithCause{catalogError(locales.Messages.SettingsUpdateErrorInstall), err}
				}
			default:
				u.phase = updReady
			}
			if a.quitting == quitFlushing {
				a.finishTrackingQuit()
			}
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
	if u.installErr && u.offer != nil {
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
	if u.offer == nil || (u.phase != updAvailable && u.phase != updDownloading && u.phase != updReady && !u.installErr) {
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
