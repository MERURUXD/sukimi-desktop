package app

import (
	"log"
	"net/url"
	"strconv"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// deepLink represents an external navigation destination. Local widgets provide sukimi:// URLs via mygo.App.OnOpenURL.
// Notification clicks and menu bar or Dock actions also go through openLink, which handles startup, disconnection, and an open reader.
// Widget URLs carry no credentials. acct identifies the snapshot account (linkAccount); a mismatch prevents direct navigation to that title.
//
//	sukimi://home                                 Home; wait at the connection/sign-in screen until connected.
//	sukimi://home/month?day=2006-01-02&acct=…     Open Home, then expand the requested day in the large Followed Updates calendar.
//	sukimi://connect                              Same as Home; used by widgets when signed out.
//	sukimi://library  sukimi://updates            Library and Updates.
//	sukimi://downloads  sukimi://settings         Downloads and Settings; menu bar and Dock destinations.
//	sukimi://manga?id=…&acct=…[&sheet=bangumi|bangumi-match]
//	                                              Open title details with a return path to Home. The large Random Recommendations widget requests the ratings sheet;
//	                                              open Bangumi information once loaded, or manual matching if there is no linked entry.
//	sukimi://read?manga=…&chapter=…&acct=…[&back=updates]
//	                                              Open the given chapter at its previous page, returning to Home or back.
type deepKind int

const (
	deepHome deepKind = iota
	deepLibrary
	deepUpdates
	deepDownloads
	deepSettings
	deepWork
	deepRead
)

type deepLink struct {
	kind    deepKind
	manga   int
	chapter int
	back    string // Section to return to from the reader or detail view.
	acct    string
	sheet   string
}

const (
	sheetBangumi      = "bangumi"
	sheetBangumiMatch = "bangumi-match"
)

const entryWidget = "widget"

// parseDeepLink recognizes only the listed formats and rejects missing parameters or nonpositive IDs.
func parseDeepLink(raw string) (deepLink, bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "sukimi" {
		return deepLink{}, false
	}
	q := u.Query()
	id := func(key string) int {
		n, err := strconv.Atoi(q.Get(key))
		if err != nil || n <= 0 {
			return 0
		}
		return n
	}
	l := deepLink{back: sectionHome, acct: q.Get("acct")}
	switch u.Host {
	case "home", "connect":
		l.kind = deepHome
	case "library":
		l.kind = deepLibrary
	case "updates":
		l.kind = deepUpdates
	case "downloads":
		l.kind = deepDownloads
	case "settings":
		l.kind = deepSettings
	case "manga":
		l.kind, l.manga = deepWork, id("id")
		if s := q.Get("sheet"); s == sheetBangumi || s == sheetBangumiMatch {
			l.sheet = s
		}
	case "read":
		l.kind, l.manga, l.chapter = deepRead, id("manga"), id("chapter")
		if q.Get("back") == sectionUpdate {
			l.back = sectionUpdate
		}
	default:
		return deepLink{}, false
	}
	if l.kind == deepWork && l.manga == 0 || l.kind == deepRead && (l.manga == 0 || l.chapter == 0) {
		return deepLink{}, false
	}
	return l, true
}

// linkAccount is a short account-key label in widget snapshots and links. It includes no server address and is empty if the account is unknown.
func linkAccount(acct backend.Account) string {
	if k := acct.Key(); k != "" {
		return backend.DirName(k)
	}
	return ""
}

func (a *app) openURL(raw string) {
	l, ok := parseDeepLink(raw)
	if !ok {
		log.Printf("Ignoring an unrecognized link")
		return
	}
	a.openLink(l)
}

// openLink brings the window forward. Without a server connection, including offline reading, queue only the last link until the main view is available.
func (a *app) openLink(l deepLink) {
	if a.shell.show != nil {
		a.shell.show()
	}
	if a.hasActiveModal() {
		return
	}
	if a.conn != nil && (a.screen == screenMain || a.screen == screenReader) {
		a.followLink(l)
	} else {
		a.pendingLink = &l
	}
}

func (a *app) followPendingLink() {
	if l := a.pendingLink; l != nil {
		a.pendingLink = nil
		a.followLink(*l)
	}
}

func (a *app) followLink(l deepLink) {
	if a.hasActiveModal() {
		return
	}
	// A new link invalidates any pending chapter-list request that would open the reader, including a request from an earlier link.
	a.readerRequest++
	if a.screen == screenReader {
		a.leaveReader()
	}
	switch l.kind {
	case deepHome:
		a.goTo(sectionHome)
		return
	case deepLibrary:
		a.goTo(sectionLib)
		return
	case deepUpdates:
		a.goTo(sectionUpdate)
		return
	case deepDownloads:
		a.goTo(sectionDownload)
		return
	case deepSettings:
		a.goTo(sectionSettings)
		return
	}
	a.goTo(l.back)
	if l.acct != linkAccount(a.account) {
		a.say(a.messages().LinkOtherServer())
		return
	}
	m := a.mangaRef(l.manga, "", "")
	if l.kind == deepWork {
		a.openDetailFrom(m, l.back)
		if d := a.detail; d != nil && d.m == m {
			d.bgmSheet = l.sheet
		}
		return
	}
	from := entryKey(entryWidget, m.id)
	var request int
	a.detailForReading(m, l.chapter, from, func() {
		// Fall back to details when the chapter was removed or renumbered, or its list could not load. Details reports its own connection failure.
		// The failure callback also runs if a newer request superseded this one; ignore that case.
		if request == a.readerRequest && a.screen == screenMain && !a.libraryWriting {
			a.openDetailFrom(m, l.back)
		}
	}, func(d *detail) {
		a.openChapterAlone(d, d.indexOf(l.chapter), from)
	})
	request = a.readerRequest
}
