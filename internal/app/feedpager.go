package app

// feedPager owns the request state shared by Updates and History.
// Only live responses supply a cursor. A failed refresh keeps the previous live cursor.
type feedPager struct {
	next           string
	loading, stale bool
	err            catalogError
	errNext        bool
	gen            int
}

func (p *feedPager) invalidate() {
	p.stale = true
	if p.loading {
		p.gen++
		p.loading = false
	}
}

func (p *feedPager) canAppend() bool {
	return p.next != "" && !p.loading && !p.stale
}

func (p *feedPager) autoAppend(rows int) bool {
	return p.canAppend() && (p.err == nil || rows > 0 && !p.errNext)
}

type feedRequest struct {
	gen    int
	cursor string
}

func (p *feedPager) begin(next bool) (feedRequest, bool) {
	var cursor string
	if next {
		if !p.canAppend() {
			return feedRequest{}, false
		}
		cursor = p.next
	} else {
		p.gen++
		p.stale = false
	}
	p.loading = true
	return feedRequest{p.gen, cursor}, true
}

func (p *feedPager) finish(req feedRequest, next string, err error) bool {
	if req.gen != p.gen {
		return false
	}
	p.loading = false
	if err != nil {
		p.err = detailOf(err)
		p.errNext = req.cursor != ""
		return false
	}
	p.err = nil
	p.errNext = false
	p.next = next
	return true
}
