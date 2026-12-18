package widgetsnap

const Random Kind = "random"

// RandomData is the day's candidate pool of up to 20 unread library titles, selected by Day in the local calendar.
// The order is used to advance to another title. The extension owns its cursor, auto-advance, and rated-only settings.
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
