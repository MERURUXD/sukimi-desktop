package main

import (
	"context"
	"strings"
	"sync"
)

// 仅在用户点击按钮时才向 GitHub 检查更新，不自动请求。
type aboutUpdate struct {
	checking bool
	done     bool
	err      error
	result   clientUpdate
}

func (a *app) checkForUpdate() {
	u := a.clientUpdate
	if u == nil {
		u = &aboutUpdate{}
		a.clientUpdate = u
	}
	if u.checking {
		return
	}
	u.checking, u.err = true, nil
	check := a.shell.checkUpdate
	if check == nil {
		check = checkClientUpdate
	}
	a.later(func() func() {
		r, err := check(context.Background())
		return func() {
			u.checking, u.done = false, err == nil
			if err != nil {
				u.err = err
				return
			}
			u.result = r
		}
	})
}

func (a *app) aboutSettings() {
	unported("settings_about.go:app.aboutSettings")
}

// licenseParagraphs 把许可文本按空行切段，一段一个 Text，不把 57KB 塞进同一个 Text。
var licenseParagraphs = sync.OnceValue(func() []string {
	var out []string
	for _, p := range strings.Split(strings.ReplaceAll(thirdPartyLicenses, "\r\n", "\n"), "\n\n") {
		if p = strings.TrimRight(p, "\n "); strings.TrimSpace(p) != "" {
			out = append(out, p)
		}
	}
	return out
})

func (a *app) licensesSheet() {
	unported("settings_about.go:app.licensesSheet")
}
