package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"golang.org/x/mod/semver"
)

const (
	clientReleaseRepo = "MERURUXD/sukimi-desktop"
	clientReleaseAPI  = "https://api.github.com/repos/" + clientReleaseRepo + "/releases/latest"
	clientReleasePage = "https://github.com/" + clientReleaseRepo + "/releases/tag/"
	maxReleaseReply   = 1 << 20
)

type clientUpdateState uint8

const (
	clientUpdateUnpublished clientUpdateState = iota + 1
	clientUpdateCurrent
	clientUpdateAvailable
)

type clientUpdate struct {
	State   clientUpdateState
	Current string
	Latest  string
	Page    string
}

func checkClientUpdate(ctx context.Context) (clientUpdate, error) {
	client := &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	return readClientUpdate(ctx, client, clientReleaseAPI, appVersion)
}

func readClientUpdate(ctx context.Context, client *http.Client, endpoint, current string) (clientUpdate, error) {
	version := desktopSemver(current)
	if version == "" {
		return clientUpdate{}, newSettingError(settingsErrClientVersion, "当前客户端版本无法识别")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return clientUpdate{}, newSettingError(settingsErrClientEndpoint, "发布渠道地址无效")
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2026-03-10")
	req.Header.Set("User-Agent", "Sukimi-Desktop/"+current)
	res, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return clientUpdate{}, ctx.Err()
		}
		return clientUpdate{}, newSettingError(settingsErrClientUnreachable, "无法连接客户端发布渠道")
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		return clientUpdate{State: clientUpdateUnpublished, Current: current}, nil
	}
	if res.StatusCode != http.StatusOK {
		return clientUpdate{}, newSettingError(settingsErrClientHTTP, "发布渠道暂不可用（HTTP "+strconv.Itoa(res.StatusCode)+"）", strconv.Itoa(res.StatusCode))
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, maxReleaseReply+1))
	if err != nil || len(body) > maxReleaseReply {
		return clientUpdate{}, newSettingError(settingsErrClientRead, "未能读完客户端发布信息")
	}
	var release struct {
		Tag        string `json:"tag_name"`
		Draft      *bool  `json:"draft"`
		Prerelease *bool  `json:"prerelease"`
	}
	if err := json.Unmarshal(body, &release); err != nil || release.Draft == nil || release.Prerelease == nil {
		return clientUpdate{}, newSettingError(settingsErrClientIncomplete, "客户端发布信息不完整")
	}
	latest := desktopSemver(release.Tag)
	if latest == "" || *release.Draft || *release.Prerelease || semver.Prerelease(latest) != "" {
		return clientUpdate{}, newSettingError(settingsErrClientRelease, "发布渠道未返回有效的正式版本")
	}
	result := clientUpdate{State: clientUpdateCurrent, Current: current, Latest: release.Tag}
	if semver.Compare(latest, version) > 0 {
		result.State = clientUpdateAvailable
		result.Page = clientReleasePage + url.PathEscape(release.Tag)
	}
	return result, nil
}

func desktopSemver(value string) string {
	if !strings.HasPrefix(value, "v") {
		value = "v" + value
	}
	core := value
	if i := strings.IndexAny(core, "-+"); i >= 0 {
		core = core[:i]
	}
	if strings.Count(core, ".") != 2 || !semver.IsValid(value) {
		return ""
	}
	return value
}
