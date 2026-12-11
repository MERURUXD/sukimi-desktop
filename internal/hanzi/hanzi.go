// Package hanzi 在简体与繁体汉字之间逐字转换，用来让繁简两种写法的书名对得上。
//
// 数据是 OpenCC 的单字表（opencc/ 下，Apache-2.0）。只做逐字转换，不分词：
// 一字对多字时取 OpenCC 排在第一位的写法，所以转出来的书名不一定是规范用字，
// 但同一个字两边总是转成同一个结果，用来比较书名和生成搜索词足够。
package hanzi

import (
	_ "embed"
	"strings"
	"sync"
	"unicode/utf8"
)

//go:embed opencc/TSCharacters.txt
var tsCharacters string

//go:embed opencc/STCharacters.txt
var stCharacters string

var (
	load                        sync.Once
	toSimplified, toTraditional map[rune]rune
)

func tables() {
	load.Do(func() {
		toSimplified = parse(tsCharacters)
		toTraditional = parse(stCharacters)
	})
}

// parse 读 OpenCC 词典：每行「字<Tab>候选 候选…」，# 开头为注释。
func parse(data string) map[rune]rune {
	table := make(map[rune]rune, 5000)
	for line := range strings.Lines(data) {
		line = strings.TrimRight(line, "\r\n")
		if line == "" || line[0] == '#' {
			continue
		}
		key, values, ok := strings.Cut(line, "\t")
		first, _, _ := strings.Cut(values, " ")
		from, n := utf8.DecodeRuneInString(key)
		to, m := utf8.DecodeRuneInString(first)
		if !ok || n != len(key) || m != len(first) || from == utf8.RuneError || to == utf8.RuneError || from == to {
			continue
		}
		table[from] = to
	}
	return table
}

func convert(s string, table map[rune]rune) string {
	return strings.Map(func(r rune) rune {
		if to, ok := table[r]; ok {
			return to
		}
		return r
	}, s)
}

// Simplified 把 s 里的繁体字逐字换成简体，其余字符不变。
func Simplified(s string) string {
	tables()
	return convert(s, toSimplified)
}

// Traditional 把 s 里的简体字逐字换成繁体，其余字符不变。
func Traditional(s string) string {
	tables()
	return convert(s, toTraditional)
}

// Spellings 是 s 本身、它的简体和繁体写法，去掉重复，原文在前。
func Spellings(s string) []string {
	out := []string{s}
	for _, v := range []string{Simplified(s), Traditional(s)} {
		if v != s && (len(out) < 2 || out[1] != v) {
			out = append(out, v)
		}
	}
	return out
}
