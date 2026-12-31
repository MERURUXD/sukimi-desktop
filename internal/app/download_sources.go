package app

import "slices"

// Use only positive evidence from the current session. An incomplete
// directory must not block ordinary plugin downloads.
func (a *app) downloadSourceAllowed(id string) bool {
	if id == "" {
		return true
	}
	if sources, ok := a.conn.(interface{ IsManagedSource(string) bool }); ok && sources.IsManagedSource(id) {
		return false
	}
	if b := a.browse; b != nil {
		managed := func(s source) bool { return s.id == id && s.managed }
		return !slices.ContainsFunc(b.sources, managed) && !slices.ContainsFunc(b.unavailable, managed)
	}
	return true
}

func (a *app) canDownloadChapter(l chapterLoc) bool {
	if l.d.managed || l.ch().missing || !a.serverFileAvailable(l.ch().id) {
		return false
	}
	id := l.d.sourceID
	if id == "" && l.d.m != nil {
		id = l.d.m.source
	}
	return a.downloadSourceAllowed(id)
}
