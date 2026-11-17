package main

import "github.com/egoist/mygo/ui"

// contTicket 是继续阅读的「票据」样式。
func (a *app) contTicket(c *ui.Context, p *homePage, r homeRead, w float32) {
	a.contCard(c, p, r, w)
}
