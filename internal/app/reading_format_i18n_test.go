package app

import (
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/MERURUXD/sukimi-desktop/locales"
)

func TestReadingEnglishProgressAndByteCounts(t *testing.T) {
	en := locales.In("en")
	q := &downloads{running: true}
	for _, c := range []struct {
		what, got, want string
	}{
		{"单页下载", q.note(&download{state: backend.DownloadDownloading, pages: 1}, en), "0 / 1 page"},
		{"多页下载", q.note(&download{state: backend.DownloadDownloading, pages: 2, progress: 0.5}, en), "1 / 2 pages"},
		{"单页进度", readStat(en, &read{pages: 1}), "Read 1 / 1 page"},
		{"页码不分组", readStat(en, &read{pages: 1234, lastPage: 1000}), "Read 1001 / 1234 pages"},
		{"单字节", en.ReaderImageDecodeFailed("PNG", 1, "EOF"), "Could not decode the image (PNG, 1 byte): EOF"},
		{"多字节", en.ReaderImageDecodeFailed("PNG", 2, "EOF"), "Could not decode the image (PNG, 2 bytes): EOF"},
	} {
		if c.got != c.want {
			t.Errorf("%s: got %q, want %q", c.what, c.got, c.want)
		}
	}
}

func TestGroupSummarySingleLongChapterAcrossSources(t *testing.T) {
	const title = "The Lighthouse at the Edge of the Map"
	const name = title + " Chapter 12"
	u := &updates{rows: []update{
		{manga: 1, title: title, name: name},
		{manga: 2, title: title, name: "Ch. 12"},
	}}
	for _, lang := range []string{"zh-Hans", "en"} {
		if got := groupSummary(locales.In(lang), u, []int{0, 1}, 2); got != name {
			t.Errorf("%s: only one chapter remains after deduplication, so no additional chapter count should be appended: %q", lang, got)
		}
	}
}
