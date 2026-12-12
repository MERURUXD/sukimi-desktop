package widgetsnap

const Updates Kind = "updates"

// UpdatesData 是「追更新」小组件的快照：书库新章节按天计数，外加本周（最近 7 天，同首页「这一周」）有未读新章节的作品。
// 范围（全部 / 只看特别关心）在小组件里挑，这里两种都备好。
type UpdatesData struct {
	// Days 从 From（本地日期 2006-01-02）起到快照当天每天一格，至少覆盖本月 1 号与最近 7 天。
	From string       `json:"from"`
	Days []UpdatesDay `json:"days"`
	// Works 按最近一话未读新章节的时间从新到旧，取全部的前几部与特别关心的前几部。
	// 本周的未读话数与各部作品的未读话由小组件按条目日期重新圈：主程序没开时过了零点，最早那天要移出本周。
	Works   []UpdatesWork `json:"works"`
	Last    int64         `json:"last,omitempty"`    // 最近一话新章节抓到的时间（Unix 秒），Days 范围内
	Checked int64         `json:"checked,omitempty"` // 上次检查更新的时间，未知为 0
}

type UpdatesDay struct {
	Chapters    int `json:"n"`
	FavChapters int `json:"fav,omitempty"`
	Works       int `json:"works,omitempty"`
	FavWorks    int `json:"favWorks,omitempty"`
	Unread      int `json:"u,omitempty"` // 当天的新章节里还没读的
	FavUnread   int `json:"favU,omitempty"`
}

type UpdatesWork struct {
	Manga     int             `json:"manga"`
	Unread    []UnreadChapter `json:"chapters"` // 本周未读的新章节，早的在前；点开去第一话
	Title     string          `json:"title"`
	Latest    string          `json:"latest"`          // 最近一话未读新章节的名字
	At        int64           `json:"at"`              // 最近一话未读新章节抓到的时间
	Cover     string          `json:"cover,omitempty"` // covers/updates/ 下的文件名
	Favorite  bool            `json:"fav,omitempty"`
	Sensitive bool            `json:"sensitive,omitempty"`
}

type UnreadChapter struct {
	ID int   `json:"c"`
	At int64 `json:"at"`
}
