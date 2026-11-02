package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// fakeTokens 依次发出 tokens 里的令牌，被拒绝一次就换下一个。
type fakeTokens struct {
	mu       sync.Mutex
	tokens   []string
	rejected []string
}

func (f *fakeTokens) AccessToken(context.Context) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.tokens) == 0 {
		return "", ErrNoToken
	}
	return f.tokens[0], nil
}

func (f *fakeTokens) Reject(t string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rejected = append(f.rejected, t)
	if len(f.tokens) > 0 && f.tokens[0] == t {
		f.tokens = f.tokens[1:]
	}
}

// fakeWS 是假的 graphql-transport-ws 服务端：每条连接交给 conn 处理，记下每次 connection_init 带的令牌。
type fakeWS struct {
	t     *testing.T
	mu    sync.Mutex
	auths []string
	conn  func(n int, c *websocket.Conn, read func() wsMessage, send func(wsMessage))
}

func (f *fakeWS) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/api/graphql" {
		http.NotFound(w, r)
		return
	}
	c, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{"graphql-transport-ws"}})
	if err != nil {
		return
	}
	defer c.CloseNow()
	if c.Subprotocol() != "graphql-transport-ws" {
		f.t.Errorf("子协议 %q", c.Subprotocol())
		return
	}
	ctx := r.Context()
	read := func() wsMessage {
		_, b, err := c.Read(ctx)
		if err != nil {
			panic(http.ErrAbortHandler)
		}
		var m wsMessage
		json.Unmarshal(b, &m)
		return m
	}
	send := func(m wsMessage) {
		b, _ := json.Marshal(m)
		c.Write(ctx, websocket.MessageText, b)
	}
	init := read()
	var p struct{ Authorization string }
	json.Unmarshal(init.Payload, &p)
	f.mu.Lock()
	f.auths = append(f.auths, p.Authorization)
	n := len(f.auths)
	f.mu.Unlock()
	f.conn(n, c, read, send)
}

func (f *fakeWS) seenAuths() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.auths...)
}

func ackAndSubscribe(t *testing.T, read func() wsMessage, send func(wsMessage)) {
	send(wsMessage{Type: "connection_ack"})
	if m := read(); m.Type != "subscribe" || m.ID == "" {
		t.Errorf("收到 %+v，想要 subscribe", m)
	}
}

func next(data string) wsMessage {
	return wsMessage{ID: "1", Type: "next", Payload: json.RawMessage(`{"data":` + data + `}`)}
}

func fastLive(url string, tokens AccessTokens) *Live {
	return &Live{URL: url, Tokens: tokens, PingEvery: 20 * time.Millisecond, ReadTimeout: time.Second, RetryInitial: 10 * time.Millisecond, RetryMax: 50 * time.Millisecond}
}

func TestLiveReconnectsAfterDrop(t *testing.T) {
	ws := &fakeWS{t: t}
	ws.conn = func(n int, c *websocket.Conn, read func() wsMessage, send func(wsMessage)) {
		ackAndSubscribe(t, read, send)
		send(next(`{"n":` + string(rune('0'+n)) + `}`))
		if n == 1 {
			return // 不发关闭帧直接断开，像网络掉线
		}
		for {
			if m := read(); m.Type == "ping" {
				send(wsMessage{Type: "pong"})
			}
		}
	}
	srv := httptest.NewServer(ws)
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var mu sync.Mutex
	var got []string
	var states []bool
	l := fastLive(srv.URL, &fakeTokens{tokens: []string{"tok"}})
	l.OnState = func(up bool) { mu.Lock(); states = append(states, up); mu.Unlock() }
	err := l.Subscribe(ctx, "subscription { x }", nil, func(d json.RawMessage) {
		mu.Lock()
		got = append(got, string(d))
		if len(got) == 2 {
			cancel()
		}
		mu.Unlock()
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Subscribe 返回 %v", err)
	}
	if len(got) != 2 || got[0] != `{"n":1}` || got[1] != `{"n":2}` {
		t.Errorf("收到 %q，想要两次连接各一条", got)
	}
	if a := ws.seenAuths(); len(a) != 2 || a[0] != "tok" || a[1] != "tok" {
		t.Errorf("connection_init 带的令牌 %q，应是裸令牌", a)
	}
	if len(states) < 3 || !states[0] || states[1] || !states[2] {
		t.Errorf("连接状态 %v，想要 连上、断开、连上", states)
	}
}

func TestLiveRejectedTokenUsesNewOne(t *testing.T) {
	ws := &fakeWS{t: t}
	ws.conn = func(n int, c *websocket.Conn, read func() wsMessage, send func(wsMessage)) {
		if n == 1 {
			c.Close(closeUnauthorized, "Unauthorized")
			return
		}
		ackAndSubscribe(t, read, send)
		send(next(`{}`))
		read()
	}
	srv := httptest.NewServer(ws)
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tokens := &fakeTokens{tokens: []string{"old", "new"}}
	fastLive(srv.URL, tokens).Subscribe(ctx, "subscription { x }", nil, func(json.RawMessage) { cancel() })
	if a := ws.seenAuths(); len(a) != 2 || a[1] != "new" {
		t.Errorf("令牌 %q，被拒后应换新令牌重连", a)
	}
	if len(tokens.rejected) != 1 || tokens.rejected[0] != "old" {
		t.Errorf("被拒的令牌 %q", tokens.rejected)
	}
}

func TestLiveHeartbeat(t *testing.T) {
	ws := &fakeWS{t: t}
	ws.conn = func(n int, c *websocket.Conn, read func() wsMessage, send func(wsMessage)) {
		ackAndSubscribe(t, read, send)
		send(wsMessage{Type: "ping"})
		pings, pong := 0, false
		for pings < 2 || !pong {
			switch read().Type {
			case "ping":
				pings++
				send(wsMessage{Type: "pong"})
			case "pong":
				pong = true
			}
		}
		send(next(`{}`))
		read()
	}
	srv := httptest.NewServer(ws)
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := false
	fastLive(srv.URL, &fakeTokens{tokens: []string{"tok"}}).Subscribe(ctx, "subscription { x }", nil, func(json.RawMessage) { done = true; cancel() })
	if !done {
		t.Error("客户端没有定时发 ping 或没有回 pong")
	}
}

func TestLiveSignedOutStops(t *testing.T) {
	err := fastLive("http://127.0.0.1:1", &fakeTokens{}).Subscribe(context.Background(), "subscription { x }", nil, func(json.RawMessage) {})
	if !errors.Is(err, ErrNoToken) {
		t.Errorf("没有令牌时返回 %v，应停止并要求登录", err)
	}
}

func TestLiveNoLoginServerSendsNoAuth(t *testing.T) {
	ws := &fakeWS{t: t}
	ws.conn = func(n int, c *websocket.Conn, read func() wsMessage, send func(wsMessage)) {
		ackAndSubscribe(t, read, send)
		send(next(`{}`))
		read()
	}
	srv := httptest.NewServer(ws)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	fastLive(srv.URL, &fakeTokens{tokens: []string{""}}).Subscribe(ctx, "subscription { x }", nil, func(json.RawMessage) { cancel() })
	if a := ws.seenAuths(); len(a) != 1 || a[0] != "" {
		t.Errorf("无登录服务端收到令牌 %q", a)
	}
}

// 真服务端（v2.4.2435 实测）对无效令牌照常 ack，订阅时才回 error 报 Unauthorized。
func TestLiveUnauthorizedAfterAckRenews(t *testing.T) {
	ws := &fakeWS{t: t}
	ws.conn = func(n int, c *websocket.Conn, read func() wsMessage, send func(wsMessage)) {
		ackAndSubscribe(t, read, send)
		if n == 1 {
			send(wsMessage{ID: "1", Type: "error", Payload: json.RawMessage(`[{"message":"Exception while fetching data (/libraryUpdateStatusChanged) : Unauthorized\r\n\r\nsuwayomi...UnauthorizedException"}]`)})
			read()
			return
		}
		send(next(`{}`))
		read()
	}
	srv := httptest.NewServer(ws)
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tokens := &fakeTokens{tokens: []string{"old", "new"}}
	err := fastLive(srv.URL, tokens).Subscribe(ctx, "subscription { x }", nil, func(json.RawMessage) { cancel() })
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("订阅停在 %v，应续期后重连", err)
	}
	if a := ws.seenAuths(); len(a) != 2 || a[1] != "new" {
		t.Errorf("令牌 %q，被拒后应换新令牌重连", a)
	}
}

func TestLiveQueryErrorStops(t *testing.T) {
	ws := &fakeWS{t: t}
	ws.conn = func(n int, c *websocket.Conn, read func() wsMessage, send func(wsMessage)) {
		ackAndSubscribe(t, read, send)
		send(wsMessage{ID: "1", Type: "error", Payload: json.RawMessage(`[{"message":"Validation error\nstack"}]`)})
		read()
	}
	srv := httptest.NewServer(ws)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := fastLive(srv.URL, &fakeTokens{tokens: []string{"tok"}}).Subscribe(ctx, "subscription { x }", nil, func(json.RawMessage) {})
	if err == nil || err.Error() != "订阅出错：Validation error" {
		t.Errorf("查询本身出错时返回 %v，应停下并只留第一行", err)
	}
}
