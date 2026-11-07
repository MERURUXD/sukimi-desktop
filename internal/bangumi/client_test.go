package bangumi_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/bangumi"
)

func newClient(t *testing.T, handler http.HandlerFunc) *bangumi.Client {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	client, err := bangumi.NewClient(server.URL+"/v0", server.Client())
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func TestPublicRequestsAndSubjectData(t *testing.T) {
	var calls atomic.Int32
	client := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get("Accept") != "application/json" || !strings.HasPrefix(r.UserAgent(), "Sukimi-Desktop/") {
			t.Errorf("公开接口请求头不正确: %v", r.Header)
		}
		if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			t.Error("公开请求不能携带凭据")
		}
		if r.URL.Path == "/v0/search/subjects" {
			if r.Method != http.MethodPost || r.URL.RawQuery != "limit=10" || r.Header.Get("Content-Type") != "application/json" {
				t.Error("搜索请求不符合网页协议")
			}
			var payload struct {
				Keyword string
				Filter  struct{ Type []int }
			}
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				t.Error(err)
			}
			if payload.Keyword != "虛構漫畫" || len(payload.Filter.Type) != 1 || payload.Filter.Type[0] != 1 {
				t.Errorf("搜索词或书籍过滤错误: %+v", payload)
			}
			io.WriteString(w, `{"data":[{"id":1,"type":2,"name":"虚构动画"},{"id":0,"type":1},{"id":-4,"type":1},{"id":12,"type":1,"name":"架空の本","name_cn":"虛構漫畫","platform":"漫画","series":true},{"id":13,"type":1,"platform":"小说"},{"id":14,"type":1,"platform":"画集"}]}`)
			return
		}
		if r.Method != http.MethodGet || r.URL.Path != "/v0/subjects/12" || r.URL.RawQuery != "" {
			t.Errorf("条目请求不正确: %s %s", r.Method, r.URL)
		}
		io.WriteString(w, `{"id":12,"type":1,"name":"架空の本","name_cn":"虛構漫畫","platform":"漫画","series":true,"rating":{"score":8.2,"rank":0,"total":123,"count":{"1":1,"5":12,"10":110}},"collection":{"wish":1,"doing":2,"collect":3,"on_hold":4,"dropped":5},"tags":[{"name":"虚构","count":2},{"name":"","count":99},{"name":"三"},{"name":"四"},{"name":"五"},{"name":"六"},{"name":"七"},{"name":"八"},{"name":"不能补进前八项"}]}`)
	})
	results, err := client.Search(context.Background(), "  虛構漫畫 \n")
	if err != nil || len(results) != 3 {
		t.Fatalf("搜索应保留书籍类: %+v %v", results, err)
	}
	if best, ok := results.BestMatch(); !ok || best.ID != 12 {
		t.Fatal("应优先选择漫画系列")
	}
	subject, err := client.GetSubject(context.Background(), 12)
	if err != nil {
		t.Fatal(err)
	}
	if subject.DisplayName() != "虛構漫畫" || subject.Name != "架空の本" || !subject.Series || subject.Platform != "漫画" {
		t.Fatalf("名称/系列丢失: %+v", subject)
	}
	if !subject.Rating.HasScore() || subject.Rating.Score != 8.2 || subject.Rating.Rank != 0 || subject.Rating.Total != 123 || subject.Rating.Counts[0] != 1 || subject.Rating.Counts[4] != 12 || subject.Rating.Counts[9] != 110 {
		t.Fatalf("评分错误: %+v", subject.Rating)
	}
	if subject.Collection != (bangumi.Collection{Wish: 1, Doing: 2, Collect: 3, OnHold: 4, Dropped: 5}) || len(subject.Tags) != 7 || subject.Tags[0].Count != 2 || subject.Tags[6].Name != "八" {
		t.Fatalf("收藏/标签错误: %+v", subject)
	}
	if calls.Load() != 2 {
		t.Fatalf("请求数量错误: %d", calls.Load())
	}
}

func TestNoRatingIsSuccessful(t *testing.T) {
	for _, suffix := range []string{"", `,"rating":null`, `,"rating":{}`, `,"rating":{"score":0,"total":0}`} {
		t.Run(suffix, func(t *testing.T) {
			client := newClient(t, func(w http.ResponseWriter, r *http.Request) {
				io.WriteString(w, `{"id":12,"type":1,"name":"原名"`+suffix+`}`)
			})
			subject, err := client.GetSubject(context.Background(), 12)
			if err != nil || subject.Rating.HasScore() || subject.DisplayName() != "原名" {
				t.Fatalf("无评分应成功返回: %+v %v", subject, err)
			}
		})
	}
}

func TestHTTPFailures(t *testing.T) {
	for _, method := range []string{"subject", "search"} {
		for _, status := range []int{201, 204, 301, 400, 401, 403, 404, 429, 500, 503} {
			t.Run(method+http.StatusText(status), func(t *testing.T) {
				var calls atomic.Int32
				client := newClient(t, func(w http.ResponseWriter, r *http.Request) {
					calls.Add(1)
					w.Header().Set("Retry-After", "120")
					w.WriteHeader(status)
					io.WriteString(w, "虚构敏感响应正文")
				})
				var err error
				if method == "subject" {
					_, err = client.GetSubject(context.Background(), 12)
				} else {
					_, err = client.Search(context.Background(), "虚构")
				}
				if err == nil || strings.Contains(err.Error(), "敏感") {
					t.Fatalf("错误响应不能成功或泄漏正文: %v", err)
				}
				if status == 404 && method == "subject" {
					if !errors.Is(err, bangumi.ErrMissing) || strings.Contains(err.Error(), "不存在") {
						t.Fatalf("404只表示无法公开访问: %v", err)
					}
				} else {
					var statusErr *bangumi.HTTPError
					if !errors.As(err, &statusErr) || statusErr.StatusCode != status || statusErr.RetryAfter != "120" {
						t.Fatalf("应保留状态及限流信息: %v", err)
					}
				}
				if (status == 429) != errors.Is(err, bangumi.ErrRateLimited) || calls.Load() != 1 {
					t.Fatalf("限流不应自动重试: %v %d", err, calls.Load())
				}
			})
		}
	}
}

func TestInvalidResponse(t *testing.T) {
	for _, body := range []string{"", `{`, `[]`, `null`, `{} {}`, `{"id":99,"type":1}`, `{"id":12,"type":2}`, `{"id":12}`, `{"id":"12","type":1}`, `{"id":12,"type":1,"rating":{"score":"8"}}`, `{"id":12,"type":1,"rating":{"score":11}}`, `{"id":12,"type":1,"rating":{"score":-1}}`, `{"id":12,"type":1,"rating":{"total":-1}}`, `{"id":12,"type":1,"rating":{"rank":-1}}`, `{"id":12,"type":1,"rating":{"count":{"1":-1}}}`} {
		t.Run(body, func(t *testing.T) {
			client := newClient(t, func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, body) })
			if _, err := client.GetSubject(context.Background(), 12); !errors.Is(err, bangumi.ErrInvalidResponse) {
				t.Fatalf("应拒绝损坏条目: %v", err)
			}
		})
	}
	for _, body := range []string{"", `null`, `[]`, `{"data":{}}`, `{"data":[{"id":12,"type":1,"rating":{"score":99}}]}`} {
		t.Run("搜索"+body, func(t *testing.T) {
			client := newClient(t, func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, body) })
			if _, err := client.Search(context.Background(), "虚构"); !errors.Is(err, bangumi.ErrInvalidResponse) {
				t.Fatalf("应拒绝损坏搜索: %v", err)
			}
		})
	}
	for _, body := range []string{`{}`, `{"data":null}`, `{"data":[]}`} {
		t.Run("空搜索"+body, func(t *testing.T) {
			client := newClient(t, func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, body) })
			if result, err := client.Search(context.Background(), "虚构"); err != nil || len(result) != 0 {
				t.Fatalf("空结果应成功: %v %v", result, err)
			}
		})
	}
}

func TestResponseSizeLimit(t *testing.T) {
	for _, method := range []string{"subject", "search"} {
		t.Run(method, func(t *testing.T) {
			client := newClient(t, func(w http.ResponseWriter, r *http.Request) {
				io.WriteString(w, strings.Repeat(" ", bangumi.MaxResponseBytes+1))
			})
			var err error
			if method == "subject" {
				_, err = client.GetSubject(context.Background(), 12)
			} else {
				_, err = client.Search(context.Background(), "虚构")
			}
			if !errors.Is(err, bangumi.ErrResponseTooLarge) {
				t.Fatalf("应限制响应体: %v", err)
			}
		})
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestInputValidationAndDefaults(t *testing.T) {
	for _, base := range []string{"file:///tmp", "ftp://example.invalid", "https://", "https://user:fake@example.invalid", "https://example.invalid/?x=1", "https://example.invalid/#x", "https://example.invalid/?", ":bad"} {
		if _, err := bangumi.NewClient(base, nil); !errors.Is(err, bangumi.ErrInvalidInput) {
			t.Errorf("应拒绝无效地址 %q: %v", base, err)
		}
	}
	var calls atomic.Int32
	client, err := bangumi.NewClient("", &http.Client{Timeout: time.Minute, Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		if r.URL.String() != bangumi.DefaultBaseURL+"/subjects/12" {
			t.Error("默认端点必须来自网页")
		}
		deadline, ok := r.Context().Deadline()
		if !ok || time.Until(deadline) > bangumi.RequestTimeout || time.Until(deadline) < 9*time.Second {
			t.Error("每次请求必须有超时上限")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"id":12,"type":1}`)), Header: make(http.Header)}, nil
	})})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{0, -1} {
		if _, err := client.GetSubject(context.Background(), id); !errors.Is(err, bangumi.ErrInvalidInput) {
			t.Fatal(err)
		}
	}
	for _, q := range []string{"", " \t\n\u3000"} {
		if _, err := client.Search(context.Background(), q); !errors.Is(err, bangumi.ErrInvalidInput) {
			t.Fatal(err)
		}
	}
	if calls.Load() != 0 {
		t.Fatal("无效输入不能发请求")
	}
	if _, err := client.GetSubject(context.Background(), 12); err != nil {
		t.Fatal(err)
	}
}

func TestCookieIsolationAndNoRedirect(t *testing.T) {
	var external atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { external.Add(1) }))
	defer target.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" {
			t.Error("公开请求泄漏了会话")
		}
		http.Redirect(w, r, target.URL, http.StatusFound)
	}))
	defer server.Close()
	jar, _ := cookiejar.New(nil)
	u, _ := url.Parse(server.URL)
	jar.SetCookies(u, []*http.Cookie{{Name: "fictional_session", Value: "fictional"}})
	var redirectCalls atomic.Int32
	injected := server.Client()
	injected.Jar = jar
	injected.Timeout = time.Minute
	injected.CheckRedirect = func(*http.Request, []*http.Request) error { redirectCalls.Add(1); return nil }
	client, err := bangumi.NewClient(server.URL, injected)
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.GetSubject(context.Background(), 12)
	var statusErr *bangumi.HTTPError
	if !errors.As(err, &statusErr) || statusErr.StatusCode != 302 || external.Load() != 0 || redirectCalls.Load() != 0 {
		t.Fatalf("不应跟随跳转: %v", err)
	}
	if injected.Jar != jar || injected.Timeout != time.Minute || injected.CheckRedirect == nil || len(jar.Cookies(u)) != 1 {
		t.Fatal("不能改动调用方客户端")
	}
}

func TestCancellationTimeoutAndTransportFailure(t *testing.T) {
	client := newClient(t, func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := client.GetSubject(cancelled, 12); !errors.Is(err, context.Canceled) {
		t.Fatalf("取消必须可识别: %v", err)
	}
	ctx, done := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer done()
	if _, err := client.GetSubject(ctx, 12); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("调用方超时必须可识别: %v", err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer server.Close()
	h := server.Client()
	h.Timeout = 40 * time.Millisecond
	short, err := bangumi.NewClient(server.URL, h)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := short.GetSubject(context.Background(), 12); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("读取响应体也必须超时: %v", err)
	}
	failure := errors.New("虚构传输失败")
	broken, _ := bangumi.NewClient("", &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) { return nil, failure })})
	if _, err := broken.Search(context.Background(), "虚构"); !errors.Is(err, failure) {
		t.Fatalf("传输失败应保留原因: %v", err)
	}
}
