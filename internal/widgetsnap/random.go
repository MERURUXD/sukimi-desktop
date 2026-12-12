package widgetsnap

const Random Kind = "random"

// RandomData 是「随机推荐」的候选池：书库里还没开始读的作品按 Day（本地日期）挑出的至多 20 部，
// 顺序即「换一部」的顺序。游标、自动换与「只推荐有评分的」都是扩展自己的设置，不在这里。
type RandomData struct {
	Day   string       `json:"day"`
	Items []RandomItem `json:"items"`
}

type RandomItem struct {
	Manga     int        `json:"manga"`
	Title     string     `json:"title"`
	Author    string     `json:"author,omitempty"`
	Chapters  int        `json:"chapters"`
	Source    string     `json:"source,omitempty"`
	Status    string     `json:"status,omitempty"` // 按快照语言写好的连载状态
	Genres    []string   `json:"genres,omitempty"`
	Cover     string     `json:"cover,omitempty"`
	Sensitive bool       `json:"sensitive,omitempty"`
	Bgm       *RandomBgm `json:"bgm,omitempty"` // nil：bgm.tv 连不上，也没有缓存
}

type BgmState string

const (
	BgmSure    BgmState = "sure"    // 手动选定或绑了 Bangumi 追踪
	BgmGuess   BgmState = "guess"   // 按书名自动匹配
	BgmMissing BgmState = "missing" // 没找到条目，或手动排除了匹配
)

// RandomBgm 是 Bangumi 站内评分。Score 为 0 是有条目但还没人评分。
type RandomBgm struct {
	State  BgmState `json:"state"`
	Score  float64  `json:"score,omitempty"`
	Word   string   `json:"word,omitempty"` // 按快照语言写好的评价词
	Rank   int      `json:"rank,omitempty"`
	Votes  int      `json:"votes,omitempty"`
	Counts [10]int  `json:"counts"` // 下标 0 是 1 分
}
