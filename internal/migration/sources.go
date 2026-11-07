package migration

import "strings"

type Source struct {
	ID, Lang string
}

// Sources 保留图源原顺序；没有同语候选时回退到全部候选。
func Sources(sources []Source, currentID, currentLang string, all bool) []Source {
	var others, same []Source
	base := languageBase(currentLang)
	for _, s := range sources {
		if s.ID == "0" || s.ID == currentID {
			continue
		}
		others = append(others, s)
		if !all && base != "" && (strings.EqualFold(s.Lang, "all") || languageBase(s.Lang) == base) {
			same = append(same, s)
		}
	}
	if len(same) > 0 {
		return same
	}
	return others
}

func languageBase(lang string) string {
	base, _, _ := strings.Cut(lang, "-")
	return strings.ToLower(base)
}
