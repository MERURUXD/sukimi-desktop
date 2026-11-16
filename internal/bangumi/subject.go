// Package bangumi 只读取 Bangumi 公开条目，不依赖 Suwayomi 会话。
package bangumi

import (
	"errors"
	"net/url"
	"strconv"
	"strings"
)

var (
	ErrInvalidInput     = errors.New("Bangumi 输入无效")
	ErrMissing          = errors.New("Bangumi 条目暂不可公开访问")
	ErrInvalidResponse  = errors.New("Bangumi 响应无效")
	ErrResponseTooLarge = errors.New("Bangumi 响应过大")
	ErrRateLimited      = errors.New("Bangumi 请求被限流")
)

type Rating struct {
	Score float64
	// Rank 为 0 时尚无排名，不能据此判断是否有评分。
	Rank  int
	Total int
	// Counts 的下标 0 对应 1 分，与网页版的评分分布一致。
	Counts [10]int
}

// HasScore 沿用网页版以正分数判断有无评分的规则。
func (r Rating) HasScore() bool { return r.Score > 0 }

type Subject struct {
	ID         int64
	Name       string
	NameCN     string
	Platform   string
	Series     bool
	Rating     Rating
	Collection Collection
	Tags       []Tag
}

type Collection struct{ Wish, Doing, Collect, OnHold, Dropped int }
type Tag struct {
	Name  string
	Count int
}

// DisplayName 保留原始简繁不做转换。
func (s Subject) DisplayName() string {
	if s.NameCN != "" {
		return s.NameCN
	}
	return s.Name
}

// SearchResult 保留接口顺序及书籍类结果，包含小说、画集和漫画单行本。
type SearchResult []Subject

// BestMatch 沿用网页版优先级（漫画系列 > 漫画 > 系列），不自动匹配普通书籍。
func (r SearchResult) BestMatch() (Subject, bool) {
	for _, matches := range []func(Subject) bool{
		func(s Subject) bool { return s.Platform == "漫画" && s.Series },
		func(s Subject) bool { return s.Platform == "漫画" },
		func(s Subject) bool { return s.Series },
	} {
		for _, s := range r {
			if matches(s) {
				return s, true
			}
		}
	}
	return Subject{}, false
}

func ParseSubjectID(input string) (int64, error) {
	value := strings.TrimSpace(input)
	if u, err := url.Parse(value); err == nil && u.IsAbs() {
		if (u.Scheme != "https" && u.Scheme != "http") || u.User != nil || u.Port() != "" {
			return 0, ErrInvalidInput
		}
		switch strings.ToLower(u.Host) {
		case "bgm.tv", "bangumi.tv", "chii.in":
		default:
			return 0, ErrInvalidInput
		}
		path := strings.TrimSuffix(u.EscapedPath(), "/")
		if !strings.HasPrefix(path, "/subject/") {
			return 0, ErrInvalidInput
		}
		value = strings.TrimPrefix(path, "/subject/")
	}
	if value == "" {
		return 0, ErrInvalidInput
	}
	for _, digit := range value {
		if digit < '0' || digit > '9' {
			return 0, ErrInvalidInput
		}
	}
	id, err := strconv.ParseInt(value, 10, 64)
	if err != nil || id <= 0 {
		return 0, ErrInvalidInput
	}
	return id, nil
}
