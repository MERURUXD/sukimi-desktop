package widgetsnap

const Stats Kind = "stats"

// StatsData 是「阅读统计」：热力图从 From（周一）起逐日到快照当天，只算读完的话，口径同首页阅读统计。
// 周、月两种范围与本月、上月同期的话数由小组件按 Heat 自己算（过了零点、月初也对）；连续天数要更早的记录，由主程序算好。
type StatsData struct {
	From      string    `json:"from"`
	Heat      []int     `json:"heat"`
	WeekWorks int       `json:"weekWorks"` // 本周读过的作品（含没读完的）
	Streak    int       `json:"streak"`
	Longest   int       `json:"longest"` // 首页热力图一年内最长的连续天数
	Top       *StatsTop `json:"top,omitempty"`
}

// StatsTop 是近 30 天读完最多的作品。
type StatsTop struct {
	Manga     int    `json:"manga"`
	Title     string `json:"title"`
	N         int    `json:"n"`
	Cover     string `json:"cover,omitempty"`
	Sensitive bool   `json:"sensitive,omitempty"`
}
