package shiki_test

import (
	"slices"
	"testing"
)

// 备份导进来的作品落在认不出的图源上，那个图源答应备份里的 Mihon 图源 ID；作品地址原样保留。
func TestOriginsCarryMihonSourceIDs(t *testing.T) {
	_, se := seeded(t)
	got, err := se.Origins(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Manga) != 2 {
		t.Fatalf("Unexpected works: %+v", got.Manga)
	}
	var urls []string
	for _, m := range got.Manga {
		if !slices.Equal(got.Mihon[m.Source], []string{"4242"}) {
			t.Fatalf("Unexpected origin response for title %d from source %s: %v", m.ID, m.Source, got.Mihon[m.Source])
		}
		urls = append(urls, m.URL)
	}
	slices.Sort(urls)
	if !slices.Equal(urls, []string{"/m/fog", "/m/star"}) {
		t.Fatalf("Unexpected address: %v", urls)
	}
}
