package suwayomi

import (
	"regexp"
	"strconv"
)

const MinServerVersion = "v2.4.2366"

var versionRE = regexp.MustCompile(`^v?(\d+)\.(\d+)\.(\d+)`)

// ServerTooOld 在版本号无法识别时返回 known=false 且不判为过旧，以免拦截自编译或预览版服务端。
func ServerTooOld(version string) (old, known bool) {
	v, ok := parseVersion(version)
	if !ok {
		return false, false
	}
	min, _ := parseVersion(MinServerVersion)
	for i := range v {
		if v[i] != min[i] {
			return v[i] < min[i], true
		}
	}
	return false, true
}

func parseVersion(s string) ([3]int, bool) {
	m := versionRE.FindStringSubmatch(s)
	if m == nil {
		return [3]int{}, false
	}
	var v [3]int
	for i := range v {
		v[i], _ = strconv.Atoi(m[i+1])
	}
	return v, true
}
