package api

import (
	"regexp"
	"strconv"
)

// MinServerVersion 是 Sukimi 支持的最低服务端版本，查询和写入按这一版的接口写。
const MinServerVersion = "v2.4.2366"

var versionRE = regexp.MustCompile(`^v?(\d+)\.(\d+)\.(\d+)`)

// ServerTooOld 比较服务端报的版本号和 MinServerVersion。认不出版本号时 known 为假，
// 不当作太旧：自己编译的、预览版的版本号写法不一定一样，拦下来反而用不了。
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
