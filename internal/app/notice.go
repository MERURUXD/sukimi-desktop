package app

import (
	"bytes"
	"image"
	"image/png"
	"strconv"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/marks"
	"github.com/MERURUXD/sukimi-desktop/locales"
	xdraw "golang.org/x/image/draw"
)

const noticeChapters = "new-chapters"

// 超过此数量合并为一条汇总通知，避免刷屏。
const noticeEach = 3

// 通知封面的长边像素，够 Windows 通知大图标在高缩放下清晰。
const noticeImageMax = 256

// manga 为 0 表示多部合并的汇总通知，不带封面。
type chapterNotice struct {
	id, title, chapter string
	count, manga       int
	cover, source      string
	series             [noticeEach]string
}

// rows 须按抓取时间降序排列（新的在前）。
func (a *app) chapterNotices(rows []update, since int64) []chapterNotice {
	type group struct {
		id    string
		first update
		n     int
	}
	var groups []*group
	at := map[string]*group{}
	for _, r := range rows {
		if r.fetched <= since || r.read {
			continue
		}
		id := noticeChapters + "-" + strconv.Itoa(r.manga)
		if w := a.personalWork(r.manga); w != nil {
			id = noticeChapters + "-work-" + strconv.FormatInt(w.ID, 10)
		}
		g := at[id]
		if g == nil {
			g = &group{id: id, first: r}
			at[id] = g
			groups = append(groups, g)
		}
		g.n++
	}
	if len(groups) > noticeEach {
		n := chapterNotice{id: noticeChapters, count: len(groups)}
		for i, g := range groups[:noticeEach] {
			n.series[i] = g.first.title
		}
		return []chapterNotice{n}
	}
	var out []chapterNotice
	for _, g := range groups {
		f := g.first
		out = append(out, chapterNotice{
			id: g.id, title: f.title, chapter: f.name,
			count: g.n, manga: f.manga, cover: f.cover, source: f.sourceID,
		})
	}
	return out
}

func (n chapterNotice) text(m locales.Messages) (title, body string) {
	if n.manga == 0 {
		return m.NoticeSeriesCount(n.count), m.NoticeSeriesList(n.series[0], n.series[1], n.series[2])
	}
	if n.count > 1 {
		return n.title, m.NoticeChapters(n.chapter, n.count)
	}
	return n.title, m.NoticeChapter(n.chapter)
}

// 仅挂在全量重取列表之后（开机、检查结束、重连均经此），newest 为秒级时间戳。
func (a *app) noticeFeed(rows []update, newest int64) {
	// 检查到一半时先不算：这一轮结束还会重取，到时一起提醒
	if a.job != nil && a.job.running {
		return
	}
	since := a.cfg.NoticeSince
	// 列表是空的也记一个基线，之后的第一批新章节才不会被当成「头一次」
	newest = max(newest, 1)
	if newest <= since {
		return
	}
	// 关着提醒、人就在窗口前时也照样挪基线：不然之后会把攒下的旧章节一口气倒出来
	a.cfg.NoticeSince = newest
	a.saveConfig()
	// since 为 0 是头一次连这台服务端：只记基线，不把已有的更新都提醒一遍
	if since == 0 || !a.cfg.chapterNotice() || a.shell.notify == nil {
		return
	}
	if a.shell.focused != nil && a.shell.focused() {
		return
	}
	a.feedNotices(rows, since)
}

// 只提醒特别关心时要等特别关心标记读到最新的才筛得了：开机补发时标记多半还在路上，先攒着（见 flushNotices）。
// 先筛再分组，几部合并的汇总通知里也只算特别关心的。
func (a *app) feedNotices(rows []update, since int64) {
	if !a.cfg.NoticeFavorites && a.personalMarksKnown() {
		a.sendNotices(a.chapterNotices(rows, since))
		return
	}
	a.heldFeeds = append(a.heldFeeds, func() {
		if a.cfg.NoticeFavorites {
			rows = a.favoriteRows(rows)
		}
		if ns := a.chapterNotices(rows, since); len(ns) > 0 {
			a.sendNotices(ns)
		}
	})
	a.flushNotices()
}

// favoriteRows 只留特别关心作品的章节；标记等不来（取不到账号、读失败）时判断不了，一条都不留。
func (a *app) favoriteRows(rows []update) []update {
	if !a.marksReady(marks.Favorite) {
		return nil
	}
	favorites := a.markTimes(marks.Favorite)
	var out []update
	for _, r := range rows {
		if _, ok := favorites[r.manga]; ok {
			out = append(out, r)
		}
	}
	return out
}

// 封面在后台取完再按原顺序一起发，几部各发一条时先后不乱；取不到的照发不带封面。
// 能不能带封面要等 NSFW 标记读到才判断得了：开机补发时标记多半还在路上，先攒着（见 flushNotices）。
func (a *app) sendNotices(ns []chapterNotice) {
	ms := make([]*manga, len(ns))
	any := false
	for i, n := range ns {
		if n.manga == 0 {
			continue
		}
		// 开机补发时书库多半还没载入，封面地址和图源取自更新列表本身
		if m := a.strayFrom(a.mangaRef(n.manga, n.title, n.cover), n.source); m.path != "" {
			ms[i], any = m, true
		}
	}
	send := func(images [][]byte) {
		// 取封面、等标记期间人可能回到了窗口前或关了提醒：发之前按当下再判断一次，不发就丢掉
		if !a.cfg.chapterNotice() || a.shell.notify == nil || a.shell.focused != nil && a.shell.focused() {
			return
		}
		for i, n := range ns {
			var img []byte
			if ms[i] != nil && a.noticeCoverShown(ms[i]) {
				img = images[i]
			}
			title, body := n.text(a.messages())
			a.shell.notify(n.id, title, body, img)
		}
	}
	if !any || a.conn == nil {
		send(make([][]byte, len(ns)))
		return
	}
	// 后台只读这份拷贝：作品对象会在界面线程被书库快照就地改写
	srcs := make([]coverSrc, len(ms))
	for i, m := range ms {
		if m != nil {
			srcs[i] = m.coverSrc()
		}
	}
	s, ctx, disk := a.conn, a.sessionCtx, a.coverCache()
	a.later(func() func() {
		images := make([][]byte, len(ns))
		for i, src := range srcs {
			if src.path == "" {
				continue
			}
			// 通知这边解不开的格式（如 AVIF）界面那边可能解得开：不当成本机文件坏了，只是不带封面
			images[i], _ = readCover(ctx, s, disk, src, func(data []byte) ([]byte, error) { return noticeImage(data), nil })
		}
		return func() {
			a.heldNotices = append(a.heldNotices, func() { send(images) })
			a.flushNotices()
		}
	})
}

// 书库载入失败、标记读到或读失败、取不到账号时都会调到这里；标记总在书库载入成功后才读，标记到了分类也齐了。
// 书库和标记都没在读、标记又没到，就是等不来了：照发，判断不了的不带封面；只提醒特别关心的则一条不发。
func (a *app) flushNotices() {
	ready := a.personalMarksKnown() && (!a.cfg.NoticeFavorites || a.marksReady(marks.Favorite))
	if len(a.heldFeeds) > 0 && (a.marks.noUser || ready || !a.busy && !a.marksLoading(marks.Favorite)) {
		feeds := a.heldFeeds
		a.heldFeeds = nil
		for _, f := range feeds {
			f()
		}
	}
	if len(a.heldNotices) == 0 {
		return
	}
	if a.cfg.nsfwBlur() && !a.marks.noUser && !a.marksReady(marks.NSFW) && (a.busy || a.marksLoading(marks.NSFW)) {
		return
	}
	held := a.heldNotices
	a.heldNotices = nil
	for _, send := range held {
		send()
	}
}

// 通知留在系统通知中心、在应用外显示，不跟 Shift + H 的临时全显走：开着模糊时 NSFW 作品和标记还没读到的一律不带封面。
func (a *app) noticeCoverShown(m *manga) bool {
	if !a.cfg.nsfwBlur() {
		return true
	}
	// 取不到账号时标记用不了，判断不了就不带（应用里那时不模糊，但通知会留在应用外）
	if !a.marksReady(marks.NSFW) {
		return false
	}
	// 整个分类标为 NSFW 要靠书库对象里的分类才判断得出
	return a.nsfwKnown() && a.mangaByID(m.id) != nil && !a.isNSFW(m)
}

// noticeImage 把封面缩到通知图标用得上的大小并统一转成 PNG（服务端封面可能是系统通知不认的 WebP）；解不开返回 nil。
func noticeImage(data []byte) []byte {
	img, err := decodeImage(data)
	if err != nil {
		return nil
	}
	b := img.Bounds()
	k := min(1, float64(noticeImageMax)/float64(max(b.Dx(), b.Dy())))
	w, h := max(1, int(float64(b.Dx())*k+0.5)), max(1, int(float64(b.Dy())*k+0.5))
	thumb := image.NewRGBA(image.Rect(0, 0, w, h))
	xdraw.CatmullRom.Scale(thumb, thumb.Bounds(), img, b, xdraw.Src, nil)
	var buf bytes.Buffer
	if png.Encode(&buf, thumb) != nil {
		return nil
	}
	return buf.Bytes()
}

// noticeClicked 应通知点按（含应用退出后从通知中心点开、重新启动的那次）：新章节通知去更新页，其余只叫出窗口。
func (a *app) noticeClicked(id string) {
	if strings.HasPrefix(id, noticeChapters) {
		a.openLink(deepLink{kind: deepUpdates, back: sectionHome})
	} else if a.shell.show != nil {
		a.shell.show()
	}
}

// 推送断线期间服务端可能已自发完成一轮更新检查，重连后靠对比检查时间补查。
func (a *app) catchUp() {
	s, ctx := a.conn, a.sessionCtx
	a.later(func() func() {
		j, err := s.UpdateStatus(ctx)
		if err != nil {
			return nil
		}
		at, err := s.LastUpdate(ctx)
		if err != nil {
			return nil
		}
		return func() {
			was := a.job != nil && a.job.running
			a.jobChanged(jobOf(j))
			// 还在查的等它结束；刚才 jobChanged 已经当结束处理过的不再来一遍
			if u := a.updates; u != nil && !was && !j.Running && at != u.lastCheck {
				a.roundEnded()
			}
		}
	})
}
