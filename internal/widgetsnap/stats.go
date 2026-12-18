package widgetsnap

const Stats Kind = "stats"

// StatsData is the reading stats snapshot. Heat counts completed chapters per day from From (Monday) through the snapshot date, matching Home.
// The widget derives week/month views and month-to-date comparisons from Heat, even after midnight or month rollover. The app computes the streak because it may require older records.
type StatsData struct {
	From      string    `json:"from"`
	Heat      []int     `json:"heat"`
	WeekWorks int       `json:"weekWorks"` // Distinct works read from Monday through the snapshot date, even if no chapter was finished.
	Streak    int       `json:"streak"`
	Longest   int       `json:"longest"` // Longest run of days with at least one completed chapter in the full Home heatmap.
	Top       *StatsTop `json:"top,omitempty"`
}

// StatsTop is the displayable work with the most chapters completed in the last 30 days, including the snapshot date.
type StatsTop struct {
	Manga     int    `json:"manga"`
	Title     string `json:"title"`
	N         int    `json:"n"`
	Cover     string `json:"cover,omitempty"`
	Sensitive bool   `json:"sensitive,omitempty"`
}
