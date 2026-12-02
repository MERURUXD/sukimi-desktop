package backend

import (
	"context"
	"errors"
	"fmt"
)

// MigrationBook 是迁移前后读的一部作品：当前账号的入库、分类与各话状态。
type MigrationBook struct {
	ID        int
	Title     string
	InLibrary bool
	SourceID  string
	// SourceName 为空且 SourceInstalled 为假时图源已不可用（扩展卸了），不能迁过去。
	SourceName      string
	SourceInstalled bool
	// Categories 只保证 ID、Default 与 Meta。
	Categories         []Category
	Unread, Downloaded int
	Chapters           []MigrationChapter
}

// MigrationChapter 是一话的话号（-1 为不知道）与当前账号的状态。
type MigrationChapter struct {
	ID                           int
	Number                       float64
	Read, Bookmarked, Downloaded bool
}

// MigrateOptions 是一起带过去的东西。MigratesAll 的服务端只看 KeepOld。
type MigrateOptions struct {
	Read, Bookmarks, Tracks bool
	// Categories 是目标作品要加进的分类（搁置算不算由界面定）。
	Categories []int
	// KeepOld 时旧作品留在书库，什么也不删；否则带完了移出书库，DeleteDownloads 时先删掉它的下载。
	KeepOld, DeleteDownloads bool
}

// MigrateStep 是迁移正在做的一步，给界面显示进度。
type MigrateStep int

const (
	MigrateAddTarget MigrateStep = iota
	MigrateCategories
	MigrateTracks
	MigrateRead
	MigrateBookmarks
	MigrateDeleteDownloads
	MigrateRemoveOld
)

// MigrateResult 说迁移做到了哪里；失败时也有意义，界面据此补本机状态、决定能不能重试。
type MigrateResult struct {
	// Attempted：发过写请求，服务端上可能已经变了，要重读。
	Attempted bool
	// Added 是这次新加进书库的目标作品。
	Added *Manga
	// PlannedRead、PlannedBookmarks 是要标的章节；Read、Bookmarked 是服务端确认了的。
	PlannedRead, Read            []int
	PlannedBookmarks, Bookmarked []int
	// Unread 是标完已读后目标作品的未读数。
	Unread  int
	Deleted []Downloaded
	// RemoveAttempted：发过移出旧作品的请求；Removed：服务端确认移出了。
	RemoveAttempted, Removed bool
	// TracksAttempted：试过绑追踪。TracksSkipped：读不到追踪，整步跳过（旧作品上的原样留着）。
	TracksAttempted, TracksSkipped bool
	// TrackFailures 是没能带过去的追踪网站名。
	TrackFailures []string
}

// MigrateStepError 是迁移在某一步失败了。
type MigrateStepError struct {
	Step MigrateStep
	Err  error
}

func (e *MigrateStepError) Error() string {
	return fmt.Sprintf("迁移第 %d 步失败：%v", e.Step, e.Err)
}
func (e *MigrateStepError) Unwrap() error { return e.Err }

// ErrStillDownloading：要删下载的旧作品还在下载，迁移什么也没删、没移出。
var ErrStillDownloading = errors.New("旧作品的章节正在下载")

// Migration 是换源迁移。作品标记（稍后再看等全局元数据，键里带作品号）由界面经 Meta 另搬。
type Migration interface {
	// MigrationBook 读一部作品；fromSource 时先让服务端从图源取最新的作品与章节。
	MigrationBook(ctx context.Context, id int, fromSource bool) (MigrationBook, error)
	// Migrate 把当前账号在 from 上的东西带到 to：入库、分类、追踪、已读、书签，按话号对上章节，
	// 选项允许时最后移出 from。只在都带过去了之后才移出旧作品。step 报告进度，可从任意 goroutine 调用。
	Migrate(ctx context.Context, from, to int, opts MigrateOptions, step func(MigrateStep)) (MigrateResult, error)
	// MigratesAll 为真时服务端总是全带（已读、书签、分类、追踪），也不删下载，界面不让选这几项。
	MigratesAll() bool
}
