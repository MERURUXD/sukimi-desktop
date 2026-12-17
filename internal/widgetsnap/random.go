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
	Status    string     `json:"status,omitempty"` // Publication status localized to the snapshot's language.
	Genres    []string   `json:"genres,omitempty"`
	Cover     string     `json:"cover,omitempty"`
	Sensitive bool       `json:"sensitive,omitempty"`
	Bgm       *RandomBgm `json:"bgm,omitempty"` // nil means no usable Bangumi result was obtained, for example if bgm.tv failed and there was no usable cached data. A confirmed miss has its own state.
}

type BgmState string

const (
	BgmSure    BgmState = "sure"    // Manually selected or linked through Bangumi tracking.
	BgmGuess   BgmState = "guess"   // Matched automatically by title.
	BgmMissing BgmState = "missing" // No entry was found, the entry was not publicly accessible, or the user explicitly ruled out a match.
)

// RandomBgm records the Bangumi match and rating. For a matched entry, a Score of 0 means no rating is available.
type RandomBgm struct {
	State  BgmState `json:"state"`
	Score  float64  `json:"score,omitempty"`
	Word   string   `json:"word,omitempty"` // Rating label localized to the snapshot's language.
	Rank   int      `json:"rank,omitempty"`
	Votes  int      `json:"votes,omitempty"`
	Counts [10]int  `json:"counts"` // Index 0 holds the vote count for a score of 1.
}
