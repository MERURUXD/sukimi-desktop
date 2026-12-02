package suwayomi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// accountServer 只答账号查询与两种章节元数据写入，记下写入的键与值。
type accountServer struct {
	mu     sync.Mutex
	user   string // CurrentUser 的回答：数字、"legacy"（旧版没有这个查询）或 "fail"
	asked  int
	writes []string // 键=值
}

func (f *accountServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var req struct {
		OperationName string
		Variables     map[string]any
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	f.mu.Lock()
	defer f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	switch req.OperationName {
	case "CurrentUser":
		f.asked++
		switch f.user {
		case "legacy":
			fmt.Fprint(w, `{"errors":[{"message":"Validation error (FieldUndefined@[user]) : Field 'user' in type 'Query' is undefined"}]}`)
		case "fail":
			fmt.Fprint(w, `{"errors":[{"message":"虚构的服务端错误"}]}`)
		default:
			fmt.Fprintf(w, `{"data":{"user":{"id":%s}}}`, f.user)
		}
	case "HideHistory", "SetPageBookmarks":
		key, value := req.Variables["key"].(string), req.Variables["value"].(string)
		f.writes = append(f.writes, key+"="+value)
		id := 7
		if v, ok := req.Variables["id"].(float64); ok {
			id = int(v)
		}
		fmt.Fprintf(w, `{"data":{"setChapterMetas":{"metas":[{"chapterId":%d,"key":%q,"value":%q}]}}}`, id, key, value)
	default:
		fmt.Fprint(w, `{"errors":[{"message":"unknown operation"}]}`)
	}
}

func (f *accountServer) set(user string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.user = user
}

func (f *accountServer) state() (int, []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.asked, slices.Clone(f.writes)
}

func accountSession(t *testing.T, user string) (*Session, *accountServer) {
	t.Helper()
	f := &accountServer{user: user}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return NewSession(srv.URL, backend.AuthNone, &backend.MemoryTokens{}, nil), f
}

// 线上键名与网页版逐字一致：账号号拼在键尾，旧版服务端是单用户 0。
func TestAccountMetaWireKeys(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct{ user, hidden, pages string }{
		{"3", "suwayomi-web.historyHiddenAt.3=1700", "sukimi.pageBookmarks.3=0,2"},
		{"legacy", "suwayomi-web.historyHiddenAt.0=1700", "sukimi.pageBookmarks.0=0,2"},
	} {
		s, f := accountSession(t, c.user)
		if err := s.HideHistory(ctx, []int{7, 8}, 1700); err != nil {
			t.Fatal(err)
		}
		if err := s.SetPageBookmarks(ctx, 7, []int{0, 2}); err != nil {
			t.Fatal(err)
		}
		asked, writes := f.state()
		if want := []string{c.hidden, c.pages}; !slices.Equal(writes, want) || asked != 1 {
			t.Errorf("%s：写了 %v（想要 %v），查了 %d 次账号", c.user, writes, want, asked)
		}
	}
}

// 查不到账号时一个写入都不发，也不记下失败：下次再查。查询失败报原因，不当成没有账号。
func TestAccountMetaUnknownUserNeverWrites(t *testing.T) {
	ctx := context.Background()
	s, f := accountSession(t, "fail")
	if err := s.HideHistory(ctx, []int{7}, 1700); err == nil || errors.Is(err, backend.ErrAccountUnknown) {
		t.Fatalf("移出历史：%v", err)
	}
	if err := s.SetPageBookmarks(ctx, 7, []int{1}); err == nil || errors.Is(err, backend.ErrAccountUnknown) {
		t.Fatalf("页书签：%v", err)
	}
	f.set("-1")
	if err := s.SetPageBookmarks(ctx, 7, []int{1}); !errors.Is(err, backend.ErrAccountUnknown) {
		t.Fatalf("没有账号时页书签：%v", err)
	}
	if asked, writes := f.state(); len(writes) != 0 || asked != 3 {
		t.Fatalf("查了 %d 次账号，写了 %v", asked, writes)
	}
	f.set("5")
	if err := s.SetPageBookmarks(ctx, 7, []int{1}); err != nil {
		t.Fatal(err)
	}
	if _, writes := f.state(); !slices.Equal(writes, []string{"sukimi.pageBookmarks.5=1"}) {
		t.Fatalf("查到账号后写了 %v", writes)
	}
}

// 退出登录（换账号）后不用上一个账号的号。
func TestAccountMetaRelookupAfterSignOut(t *testing.T) {
	ctx := context.Background()
	s, f := accountSession(t, "3")
	if id, err := s.CurrentUser(ctx); err != nil || id != 3 {
		t.Fatalf("账号 %d, %v", id, err)
	}
	f.set("4")
	if id, _ := s.CurrentUser(ctx); id != 3 {
		t.Fatalf("同一次登录里又查了一遍：%d", id)
	}
	s.SignOut()
	if err := s.HideHistory(ctx, []int{7}, 1700); err != nil {
		t.Fatal(err)
	}
	if asked, writes := f.state(); asked != 2 || !slices.Equal(writes, []string{"suwayomi-web.historyHiddenAt.4=1700"}) {
		t.Fatalf("查了 %d 次账号，写了 %v", asked, writes)
	}
}

// 读的时候只认当前账号的键；单用户还认早先不带账号号的键，取晚的那个。
func TestAccountMetaRead(t *testing.T) {
	meta := map[string]string{
		"suwayomi-web.historyHiddenAt":   "300",
		"suwayomi-web.historyHiddenAt.0": "200",
		"suwayomi-web.historyHiddenAt.9": "900",
		"sukimi.pageBookmarks.0":         " 10, 2,2,0,, -1,+4, 1.5,x,999999999999999999999999",
		"sukimi.pageBookmarks.9":         "5",
		"sukimi.reader.mode":             "strip",
	}
	single := &account{looked: true, id: 0}
	if got := single.hiddenAt(meta); got != 300 {
		t.Errorf("单用户的移除时刻 %d", got)
	}
	if got, err := single.pageBookmarks(meta); err != nil || !slices.Equal(got, []int{0, 2, 10}) {
		t.Errorf("单用户的页书签 %v, %v", got, err)
	}
	other := &account{looked: true, id: 4}
	if got := other.hiddenAt(meta); got != 0 {
		t.Errorf("按别人的记录藏了：%d", got)
	}
	if got, err := other.pageBookmarks(meta); err != nil || len(got) != 0 {
		t.Errorf("读到了别人的页书签 %v, %v", got, err)
	}
	unknown := &account{looked: true, err: errors.New("虚构的错误")}
	if got := unknown.hiddenAt(meta); got != 0 {
		t.Errorf("账号不明却藏了：%d", got)
	}
	if _, err := unknown.pageBookmarks(meta); err == nil {
		t.Error("账号不明时页书签没报错：按空列表改会冲掉已有的")
	}
	none := &account{looked: true, err: errors.New("不该查")}
	if _, err := none.pageBookmarks(map[string]string{"sukimi.reader.mode": "strip"}); err != nil {
		t.Errorf("没人记过页书签也去查账号：%v", err)
	}
}

// 作品标记在线上逐字照网页版：功能后面是账号号；别的账号的读回来不认。
func TestMarkKeysOnWire(t *testing.T) {
	for domain, wire := range map[string]string{
		"sukimi.later.42":       "sukimi.later.3.42",
		"sukimi.favorite.7":     "sukimi.favorite.3.7",
		"sukimi.nsfw.m.5":       "sukimi.nsfw.3.m.5",
		"sukimi.nsfw.s.12345":   "sukimi.nsfw.3.s.12345",
		"sukimi.tags.":          "sukimi.tags.3.",
		"sukimi.reader.mode":    "sukimi.reader.mode",
		"suwayomi-web.whatever": "suwayomi-web.whatever",
	} {
		if got := WireMarkKey(3, domain); got != wire {
			t.Errorf("WireMarkKey(%q) = %q，要 %q", domain, got, wire)
		}
		if got, ok := MarkKeyOf(3, wire); !ok || got != domain {
			t.Errorf("MarkKeyOf(%q) = %q, %v", wire, got, ok)
		}
	}
	for _, other := range []string{"sukimi.later.30.42", "sukimi.nsfw.4.m.5", "sukimi.later.42"} {
		if got, ok := MarkKeyOf(3, other); ok {
			t.Errorf("认了别的账号的 %q（%q）", other, got)
		}
	}
}
