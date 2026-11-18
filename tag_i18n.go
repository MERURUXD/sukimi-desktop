package main

import "github.com/MERURUXD/sukimi-desktop/locales"

var shelfGenreMessages = map[string]func(locales.Messages) string{
	"动作":  locales.Messages.LibraryGenreAction,
	"冒险":  locales.Messages.LibraryGenreAdventure,
	"耽美":  locales.Messages.LibraryGenreBoysLove,
	"喜剧":  locales.Messages.LibraryGenreComedy,
	"美食":  locales.Messages.LibraryGenreCooking,
	"剧情":  locales.Messages.LibraryGenreDrama,
	"奇幻":  locales.Messages.LibraryGenreFantasy,
	"百合":  locales.Messages.LibraryGenreGirlsLove,
	"治愈":  locales.Messages.LibraryGenreHealing,
	"历史":  locales.Messages.LibraryGenreHistorical,
	"恐怖":  locales.Messages.LibraryGenreHorror,
	"异世界": locales.Messages.LibraryGenreIsekai,
	"音乐":  locales.Messages.LibraryGenreMusic,
	"悬疑":  locales.Messages.LibraryGenreMystery,
	"心理":  locales.Messages.LibraryGenrePsychological,
	"恋爱":  locales.Messages.LibraryGenreRomance,
	"校园":  locales.Messages.LibraryGenreSchoolLife,
	"科幻":  locales.Messages.LibraryGenreScienceFiction,
	"日常":  locales.Messages.LibraryGenreSliceOfLife,
	"运动":  locales.Messages.LibraryGenreSports,
}

func (a *app) shelfTagLabel(m locales.Messages, name string) string {
	if message := shelfGenreMessages[name]; message != nil && !a.tagOriginals[name] {
		return message(m)
	}
	return name
}
