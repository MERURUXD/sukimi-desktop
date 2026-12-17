package widgetsnap

const Stats Kind = "stats"

// StatsData 是「阅读统计」：热力图从 From（周一）起逐日到快照当天，只算读完的话，口径同首页阅读统计。
// 周、月两种范围与本月、上月同期的话数由小组件按 Heat 自己算（过了零点、月初也对）；连续天数要更早的记录，由主程序算好。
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
