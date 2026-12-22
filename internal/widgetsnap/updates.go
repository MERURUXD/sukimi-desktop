package widgetsnap

const Updates Kind = "updates"

// UpdatesData counts newly fetched library chapters by day and includes titles with unread updates in the last seven days, matching Home's weekly view.
// Supply both all updates and favorites-only; the widget selects the scope. Favorites here are the works on shelves that notify about new chapters.
type UpdatesData struct {
	// Days has one entry per local date from From (2006-01-02) through the snapshot date. It starts at the earlier of the Monday on or before day 1 of the month and the start of the last 7 days.
	From string       `json:"from"`
	Days []UpdatesDay `json:"days"`
	// Works is the union of the top overall and top favorite works, newest first by the latest unread chapter fetch time.
	// As the rolling window advances, the widget uses its timeline entry date to trim each work's unread list and recompute unread totals.
	Works   []UpdatesWork `json:"works"`
	Last    int64         `json:"last,omitempty"`    // Latest fetch timestamp among new chapters counted in Days, in Unix seconds.
	Checked int64         `json:"checked,omitempty"` // Last update check in Unix seconds, or 0 if unknown.
	FavName string        `json:"favName,omitempty"` // What the favorites are called; empty for the widget's own copy.
}

type UpdatesDay struct {
	Chapters    int `json:"n"`
	FavChapters int `json:"fav,omitempty"`
	Works       int `json:"works,omitempty"`
	FavWorks    int `json:"favWorks,omitempty"`
	Unread      int `json:"u,omitempty"` // Number of that day's new chapters still unread.
	FavUnread   int `json:"favU,omitempty"`
}

type UpdatesWork struct {
	Manga     int             `json:"manga"`
	Unread    []UnreadChapter `json:"chapters"` // Unread new chapters from the snapshot's rolling window, earliest first by fetch time; the widget uses the first still in range for its chapter link.
	Title     string          `json:"title"`
	Latest    string          `json:"latest"`          // Title of the latest unread new chapter
	At        int64           `json:"at"`              // Fetch timestamp of the latest unread new chapter, in Unix seconds.
	Cover     string          `json:"cover,omitempty"` // Cover filename under covers/updates/.
	Favorite  bool            `json:"fav,omitempty"`
	Sensitive bool            `json:"sensitive,omitempty"`
}

type UnreadChapter struct {
	ID int   `json:"c"`
	At int64 `json:"at"`
}
