package widgetsnap

// ContinueData 是「继续阅读」小组件的快照，范围与首页「继续阅读」一致（最多 5 部，首页隐藏的不写）。
type ContinueData struct {
	Items []ContinueItem `json:"items"`
	// Empty 说明 Items 为空的原因：NeverRead 从没读过，AllRead 两周内读过的都读完了。
	Empty string `json:"empty,omitempty"`
}

const (
	NeverRead = "never"
	AllRead   = "done"
)

type ContinueItem struct {
	Manga       int    `json:"manga"`
	Chapter     int    `json:"chapter"`
	Title       string `json:"title"`
	ChapterName string `json:"chapterName"`
	Next        bool   `json:"next,omitempty"`      // 上一话读完了，指向下一话
	Page        int    `json:"page"`                // 读到第几页，从 1 起；0 为尚未开始
	Pages       int    `json:"pages"`               // 0 为页数未知
	Unread      int    `json:"unread"`              // 还剩几话未读
	ReadAt      int64  `json:"readAt"`              // Unix 秒
	Cover       string `json:"cover,omitempty"`     // covers/continue/ 下的文件名，敏感作品是模糊过的
	Tint        string `json:"tint,omitempty"`      // 封面主色 #rrggbb；封面色太淡时为空，小组件用黑白
	Meta        string `json:"meta,omitempty"`      // 作者 · 图源 · 连载状态，按 Head.Lang 拼好
	Sensitive   bool   `json:"sensitive,omitempty"` // Cover 是模糊过的
}
