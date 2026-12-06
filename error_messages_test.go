package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/url"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/locales"
)

func TestDomainErrorDetailHidesRawTransportAndSystemErrors(t *testing.T) {
	zh := locales.In("zh-Hans")
	en := locales.In("en")
	var syntaxErr error
	_ = json.Unmarshal([]byte("<html>"), &struct{}{})
	syntaxErr = json.Unmarshal([]byte("<html>"), &struct{}{})

	cases := []struct {
		name   string
		err    error
		wantZH string
		wantEN string
	}{
		{"timeout", context.DeadlineExceeded, zh.ErrorNetworkTimeout(), en.ErrorNetworkTimeout()},
		{"canceled", context.Canceled, zh.ErrorRequestCanceled(), en.ErrorRequestCanceled()},
		{"url error", &url.Error{Op: "Get", URL: "http://127.0.0.1:4567/api", Err: io.EOF}, zh.ErrorNetworkUnavailable(), en.ErrorNetworkUnavailable()},
		{"eof", io.ErrUnexpectedEOF, zh.ErrorNetworkUnavailable(), en.ErrorNetworkUnavailable()},
		{"json syntax", syntaxErr, zh.ErrorInvalidResponse(), en.ErrorInvalidResponse()},
		{"permission", fs.ErrPermission, zh.ErrorPermissionDenied(), en.ErrorPermissionDenied()},
		{"not exist", fs.ErrNotExist, zh.ErrorPathNotFound(), en.ErrorPathNotFound()},
		{"custom", errors.New("custom domain note"), "custom domain note", "custom domain note"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := errorDetail(zh, tc.err); got != tc.wantZH {
				t.Errorf("zh: got %q, want %q", got, tc.wantZH)
			}
			if got := errorDetail(en, tc.err); got != tc.wantEN {
				t.Errorf("en: got %q, want %q", got, tc.wantEN)
			}
		})
	}
}
