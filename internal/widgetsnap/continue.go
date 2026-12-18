package widgetsnap

// ContinueData is the Continue Reading widget snapshot. It matches Home's up-to-five title list and omits titles hidden on Home.
type ContinueData struct {
	Items []ContinueItem `json:"items"`
	// Empty explains why Items is empty: NeverRead means no reading, and AllRead means every title read in the last two weeks has been finished.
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
	Next        bool   `json:"next,omitempty"`      // The prior chapter is complete; this points to the next chapter.
	Page        int    `json:"page"`                // One-based reading position; zero means not started.
	Pages       int    `json:"pages"`               // Zero means the page count is unknown.
	Unread      int    `json:"unread"`              // Chapters remaining unread.
	ReadAt      int64  `json:"readAt"`              // Unix seconds.
	Cover       string `json:"cover,omitempty"`     // Filename in covers/continue/. Sensitive titles use blurred covers.
	Tint        string `json:"tint,omitempty"`      // Dominant cover color as #rrggbb. Empty for very light cover colors; the widget uses monochrome then.
	Meta        string `json:"meta,omitempty"`      // Author, source, and publication status, formatted in Head.Lang.
	Sensitive   bool   `json:"sensitive,omitempty"` // Cover refers to a blurred image.
}
