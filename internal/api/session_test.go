package api

import (
	"bytes"
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/api/apitest"
)

func loggedIn(t *testing.T, f *apitest.Server) (*Session, *MemoryTokens, string) {
	t.Helper()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	store := &MemoryTokens{}
	s := NewSession(srv.URL, AuthLogin, store, nil)
	if err := s.Login(context.Background(), apitest.Username, apitest.Password); err != nil {
		t.Fatal(err)
	}
	return s, store, srv.URL
}

func TestProbe(t *testing.T) {
	for mode, want := range map[string]AuthKind{"NONE": AuthNone, "UI_LOGIN": AuthLogin} {
		srv := httptest.NewServer(apitest.New(mode))
		info, err := Probe(context.Background(), srv.URL+"/")
		srv.Close()
		if err != nil || info.Auth != want || info.Version != "v2.4.2366" {
			t.Errorf("%s：Probe = %+v, %v", mode, info, err)
		}
	}
}

func TestLoginKeepsOnlyRefreshToken(t *testing.T) {
	f := apitest.New("UI_LOGIN")
	s, store, _ := loggedIn(t, f)
	saved, _ := store.Load()
	if saved != f.RefreshToken() || strings.Contains(saved, apitest.Password) {
		t.Errorf("本机保存了 %q，应只存续期令牌", saved)
	}
	r, err := Library(context.Background(), s)
	if err != nil || len(r.Mangas.Nodes) != 3 {
		t.Fatalf("登录后查书库：%v", err)
	}
	if !strings.HasPrefix(f.LastAuth(), "Bearer ") {
		t.Errorf("请求头 Authorization = %q", f.LastAuth())
	}
}

func TestBadLogin(t *testing.T) {
	srv := httptest.NewServer(apitest.New("UI_LOGIN"))
	defer srv.Close()
	store := &MemoryTokens{}
	err := NewSession(srv.URL, AuthLogin, store, nil).Login(context.Background(), apitest.Username, "wrong")
	if !errors.Is(err, ErrBadLogin) {
		t.Errorf("密码错时返回 %v", err)
	}
	if _, err := store.Load(); !errors.Is(err, ErrNoToken) {
		t.Error("登录失败也保存了令牌")
	}
}

func TestSimpleLoginUnsupported(t *testing.T) {
	srv := httptest.NewServer(apitest.New("SIMPLE_LOGIN"))
	defer srv.Close()
	store := &MemoryTokens{}
	err := NewSession(srv.URL, AuthLogin, store, nil).Login(context.Background(), apitest.Username, apitest.Password)
	if !errors.Is(err, ErrUnsupportedAuth) {
		t.Errorf("SIMPLE_LOGIN 服务端登录返回 %v", err)
	}
	if _, err := store.Load(); !errors.Is(err, ErrNoToken) {
		t.Error("不支持的登录方式留下了令牌")
	}
}

func TestExpiredTokenRetriesOnce(t *testing.T) {
	f := apitest.New("UI_LOGIN")
	s, _, _ := loggedIn(t, f)
	f.ExpireAll()
	r, err := Library(context.Background(), s)
	if err != nil {
		t.Fatalf("令牌过期后请求失败：%v", err)
	}
	if len(r.Mangas.Nodes) != 3 || len(r.Categories.Nodes) != 3 {
		t.Fatal("续期重试后没有填回查询结果")
	}
	if n := f.Refreshes(); n != 1 {
		t.Errorf("续期了 %d 次", n)
	}
}

func TestRenewsBeforeExpiry(t *testing.T) {
	f := apitest.New("UI_LOGIN")
	s, _, _ := loggedIn(t, f)
	first, _ := s.AccessToken(context.Background())
	s.now = func() time.Time { return time.Now().Add(f.TTL - 30*time.Second) }
	second, err := s.AccessToken(context.Background())
	if err != nil || second == first || f.Refreshes() != 1 {
		t.Errorf("快过期时没有提前续期：%v，续期 %d 次", err, f.Refreshes())
	}
}

func TestConcurrentCallersShareOneRefresh(t *testing.T) {
	f := apitest.New("UI_LOGIN")
	s, _, _ := loggedIn(t, f)
	s.Reject(must(s.AccessToken(context.Background())))
	var wg sync.WaitGroup
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := s.AccessToken(context.Background()); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if n := f.Refreshes(); n != 1 {
		t.Errorf("10 个并发请求续期了 %d 次", n)
	}
}

func TestRevokedRefreshSignsOut(t *testing.T) {
	f := apitest.New("UI_LOGIN")
	srv := httptest.NewServer(f)
	defer srv.Close()
	store := &MemoryTokens{}
	signedOut := false
	s := NewSession(srv.URL, AuthLogin, store, func() { signedOut = true })
	s.Login(context.Background(), apitest.Username, apitest.Password)
	f.RevokeRefresh()
	f.ExpireAll()
	_, err := Library(context.Background(), s)
	if !errors.Is(err, ErrNoToken) || !signedOut {
		t.Errorf("续期令牌失效：%v，提示重新登录 %v", err, signedOut)
	}
	if _, err := store.Load(); !errors.Is(err, ErrNoToken) {
		t.Error("失效的续期令牌没有删掉")
	}
}

func TestServerDownKeepsLogin(t *testing.T) {
	srv := httptest.NewServer(apitest.New("UI_LOGIN"))
	store := &MemoryTokens{}
	s := NewSession(srv.URL, AuthLogin, store, nil)
	s.Login(context.Background(), apitest.Username, apitest.Password)
	srv.Close()
	s.Reject(must(s.AccessToken(context.Background())))
	if _, err := s.AccessToken(context.Background()); err == nil || errors.Is(err, ErrNoToken) {
		t.Errorf("服务端停机时返回 %v，应是网络错误", err)
	}
	if _, err := store.Load(); err != nil {
		t.Error("服务端停机就删掉了登录令牌")
	}
}

func TestRestore(t *testing.T) {
	_, store, url := loggedIn(t, apitest.New("UI_LOGIN"))
	s := NewSession(url, AuthLogin, store, nil) // 模拟重启：内存里没有 access token
	if err := s.Restore(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := NewSession(url, AuthLogin, &MemoryTokens{}, nil).AccessToken(context.Background()); !errors.Is(err, ErrNoToken) {
		t.Errorf("没有保存令牌时返回 %v", err)
	}
}

func TestFetchCover(t *testing.T) {
	f := apitest.New("UI_LOGIN")
	s, _, _ := loggedIn(t, f)
	f.ExpireAll()
	b, err := s.Fetch(context.Background(), "/api/v1/manga/1/thumbnail")
	if err != nil || !bytes.HasPrefix(b, []byte("\x89PNG")) {
		t.Errorf("令牌过期后取封面：%v", err)
	}

	none := httptest.NewServer(apitest.New("NONE"))
	defer none.Close()
	if _, err := NewSession(none.URL, AuthNone, &MemoryTokens{}, nil).Fetch(context.Background(), "/api/v1/manga/1/thumbnail"); err != nil {
		t.Errorf("无登录服务端取封面：%v", err)
	}
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}
