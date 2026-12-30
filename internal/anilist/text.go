package anilist

import (
	"html"
	"regexp"
	"strings"
)

var (
	lineBreak  = regexp.MustCompile(`(?i)<br\s*/?>|</p>`)
	markup     = regexp.MustCompile(`<[^>]*>`)
	spoiler    = regexp.MustCompile(`(?s)~!.*?!~`)
	blankLines = regexp.MustCompile(`\n{2,}`)
	// AniList ends a synopsis with where it came from and with notes for its editors.
	creditLine = regexp.MustCompile(`(?i)^\(?source:.*$`)
	notesLine  = regexp.MustCompile(`(?i)^(notes?|note):.*$`)
)

// plainText strips the little HTML that AniList descriptions use, along with hidden spoilers, credits, and notes.
func plainText(s string) string {
	s = spoiler.ReplaceAllString(s, "")
	s = lineBreak.ReplaceAllString(s, "\n")
	s = html.UnescapeString(markup.ReplaceAllString(s, ""))
	var lines []string
	for _, line := range strings.Split(strings.ReplaceAll(s, "\r", ""), "\n") {
		line = strings.TrimSpace(line)
		if notesLine.MatchString(line) {
			break
		}
		if !creditLine.MatchString(line) {
			lines = append(lines, line)
		}
	}
	return strings.TrimSpace(blankLines.ReplaceAllString(strings.Join(lines, "\n"), "\n"))
}
