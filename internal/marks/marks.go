// Package marks defines the logical mark keys and parsing rules shared with the web app.
// The logical key format is sukimi.<feature>.<object>. The desktop app projects Shiki work-group marks into this key space.
// Suwayomi's global metadata is shared by all accounts; on the wire, the key adds an account number after the feature (sukimi.<feature>.<account>.<object>).
// The Suwayomi adapter adds that segment. Keep keys and values in sync with features/<feature>/<feature>.ts so both clients can read them.
package marks

import (
	"math"
	"strconv"
	"strings"
)

const (
	Later    = "later"
	Favorite = "favorite"
)

// ShelfKey marks a shelved category. Writers store "1"; readers check only for the key's presence.
const ShelfKey = "sukimi.shelf"

func Prefix(feature string) string {
	return "sukimi." + feature + "."
}

func Key(feature string, id int) string {
	return Prefix(feature) + strconv.Itoa(id)
}

// Times uses Number()-like parsing for key suffixes and values to recognize marks saved by the web app.
func Times(feature string, metas map[string]string) map[int]int64 {
	prefix := Prefix(feature)
	out := map[int]int64{}
	for key, value := range metas {
		rest, ok := strings.CutPrefix(key, prefix)
		if !ok {
			continue
		}
		id, ok := jsNumber(rest)
		if !ok || id <= 0 || id != math.Trunc(id) || id > maxSafe {
			continue
		}
		at, ok := jsNumber(value)
		if !ok || at < 0 {
			continue
		}
		// Flooring preserves the strict comparison with whole seconds in CaughtUp for timestamps in range.
		out[int(id)] = int64(math.Floor(at))
	}
	return out
}

// CaughtUp reports whether a title is eligible for automatic removal from Read later.
// Zero unread chapters does not count if no chapters are known, which can happen outside the library.
// Require a read timestamp strictly after the mark so already caught-up titles do not disappear immediately.
// lastReadAt and at are both in seconds.
func CaughtUp(hasChapters bool, unread int, lastReadAt, at int64) bool {
	return hasChapters && unread == 0 && lastReadAt > at
}

const maxSafe = 1<<53 - 1 // JS Number.MAX_SAFE_INTEGER

// jsNumber approximates JS Number(s) for finite values. Blank input is zero; radix-prefixed integers are rejected.
func jsNumber(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, true
	}
	if strings.ContainsAny(s, "_pPxX") || strings.EqualFold(strings.TrimLeft(s, "+-"), "inf") ||
		strings.EqualFold(strings.TrimLeft(s, "+-"), "infinity") {
		return 0, false
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, false
	}
	return f, true
}
