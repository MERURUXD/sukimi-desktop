package marks

import (
	"math"
	"strconv"
	"strings"
)

func PersonalKey(feature string, id int) string {
	if feature == NSFW {
		return NSFWMangaKey(id)
	}
	return Key(feature, id)
}

// PersonalKeyID includes legacy aliases recognized by the original readers.
func PersonalKeyID(key string) (int, bool) {
	for _, feature := range []string{Favorite, Later, Tags, NSFW} {
		prefix := Prefix(feature)
		if feature == NSFW {
			prefix += "m."
		}
		raw, ok := strings.CutPrefix(key, prefix)
		if !ok {
			continue
		}
		n, valid := jsNumber(raw)
		if !valid || n <= 0 || n > maxSafe || n != math.Trunc(n) {
			return 0, false
		}
		id := int(n)
		return id, feature != NSFW || raw == strconv.Itoa(id)
	}
	return 0, false
}
