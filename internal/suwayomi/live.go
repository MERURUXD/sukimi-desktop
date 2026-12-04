package suwayomi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/coder/websocket"
)

// AccessTokens 给订阅连接提供令牌。Reject 告诉它服务端拒绝了某个令牌，下次要换新的。
type AccessTokens interface {
	AccessToken(ctx context.Context) (string, error) // 无登录的服务端返回 ""
	Reject(token string)
}

// Live 按 graphql-transport-ws 协议维持一个订阅：断线自动重连、定时心跳。
// 服务端只在 connection_init 时核对令牌，所以每次连接都现取令牌，续期后的新令牌才用得上。
// genqlient 自带的订阅客户端不发心跳、不重连、令牌固定，因此自己写这一层。
type Live struct {
	URL    string // http(s)://服务端，和 HTTP 请求用同一个地址
	Tokens AccessTokens
	// OnState 在连上（收到 connection_ack）和断开时调用，可为 nil。和 onData 一样在后台 goroutine 里调用。
	OnState func(connected bool)

	// 以下为 0 时用默认值，测试里调小
	PingEvery    time.Duration
	ReadTimeout  time.Duration
	RetryInitial time.Duration
	RetryMax     time.Duration
}

const (
	defaultPingEvery   = 15 * time.Second // 和网页版 graphql-ws 的 keepAlive 一致
	defaultReadTimeout = 45 * time.Second // 三次心跳都没回音就当断线
	defaultRetryInit   = time.Second
	defaultRetryMax    = 30 * time.Second
	// 服务端在 connection_init 鉴权失败时用的关闭码（graphql-ws 约定）
	closeUnauthorized = 4401
	closeForbidden    = 4403
)

// Subscribe 持续重连直到 ctx 取消或遇到永久错误；onData 在后台 goroutine 中调用。
func (l *Live) Subscribe(ctx context.Context, query string, vars map[string]any, onData func(json.RawMessage)) error {
	wait := or(l.RetryInitial, defaultRetryInit)
	for {
		acked, err := l.once(ctx, query, vars, onData)
		if acked && l.OnState != nil {
			l.OnState(false)
		}
		var stop *permanentError
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case errors.As(err, &stop):
			return stop.err
		case errors.Is(err, errMalformedFrame):
			// 断网重连是常事不记；服务端发来解不开的帧多半是版本不对，重连也好不了，留个线索
			log.Printf("实时推送：%v，重连", err)
		}
		if acked {
			wait = or(l.RetryInitial, defaultRetryInit)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
		wait = min(wait*2, or(l.RetryMax, defaultRetryMax))
	}
}

// errMalformedFrame：服务端发来的订阅帧解不开（不含帧内容，免得带出令牌）。
var errMalformedFrame = errors.New("订阅消息格式不对")

type permanentError struct{ err error }

func (e *permanentError) Error() string { return e.err.Error() }

type wsMessage struct {
	ID      string          `json:"id,omitempty"`
	Type    string          `json:"type"`
	Payload json.RawMessage `json:"payload,omitempty"`
}

func (l *Live) once(ctx context.Context, query string, vars map[string]any, onData func(json.RawMessage)) (acked bool, err error) {
	token, err := l.Tokens.AccessToken(ctx)
	if errors.Is(err, backend.ErrNoToken) {
		return false, &permanentError{err}
	}
	if err != nil {
		return false, err
	}

	dialCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(dialCtx, wsURL(l.URL), &websocket.DialOptions{Subprotocols: []string{"graphql-transport-ws"}})
	if err != nil {
		return false, err
	}
	defer conn.CloseNow()
	// 下载队列的推送可能很长，默认 32KB 不够
	conn.SetReadLimit(8 << 20)

	send := func(m wsMessage) error {
		b, _ := json.Marshal(m)
		wctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		return conn.Write(wctx, websocket.MessageText, b)
	}

	init := wsMessage{Type: "connection_init"}
	if token != "" {
		// 服务端读 payload.Authorization，要不带 "Bearer " 的裸令牌
		init.Payload, _ = json.Marshal(map[string]string{"Authorization": token})
	}
	if err := send(init); err != nil {
		return false, err
	}

	readTimeout := or(l.ReadTimeout, defaultReadTimeout)
	read := func() (wsMessage, error) {
		rctx, cancel := context.WithTimeout(ctx, readTimeout)
		defer cancel()
		_, b, err := conn.Read(rctx)
		if err != nil {
			if code := websocket.CloseStatus(err); code == closeUnauthorized || code == closeForbidden {
				l.Tokens.Reject(token)
			}
			return wsMessage{}, err
		}
		var m wsMessage
		if err := json.Unmarshal(b, &m); err != nil {
			return wsMessage{}, fmt.Errorf("%w：%w", errMalformedFrame, err)
		}
		return m, nil
	}

	for {
		m, err := read()
		if err != nil {
			return false, err
		}
		if m.Type == "connection_ack" {
			break
		}
		if m.Type == "ping" {
			if err := send(wsMessage{Type: "pong"}); err != nil {
				return false, err
			}
		}
	}
	if l.OnState != nil {
		l.OnState(true)
	}

	payload, _ := json.Marshal(map[string]any{"query": query, "variables": vars})
	if err := send(wsMessage{ID: "1", Type: "subscribe", Payload: payload}); err != nil {
		return true, err
	}

	pingCtx, stopPing := context.WithCancel(ctx)
	defer stopPing()
	go func() {
		t := time.NewTicker(or(l.PingEvery, defaultPingEvery))
		defer t.Stop()
		for {
			select {
			case <-pingCtx.Done():
				return
			case <-t.C:
				if send(wsMessage{Type: "ping"}) != nil {
					return
				}
			}
		}
	}()

	for {
		m, err := read()
		if err != nil {
			return true, err
		}
		switch m.Type {
		case "ping":
			if err := send(wsMessage{Type: "pong"}); err != nil {
				return true, err
			}
		case "next":
			var p struct {
				Data   json.RawMessage            `json:"data"`
				Errors []struct{ Message string } `json:"errors"`
			}
			if err := json.Unmarshal(m.Payload, &p); err != nil {
				return true, fmt.Errorf("%w：%w", errMalformedFrame, err)
			}
			if len(p.Errors) > 0 {
				return l.subscriptionError(token, p.Errors[0].Message)
			}
			onData(p.Data)
		case "error":
			var errs []struct{ Message string }
			json.Unmarshal(m.Payload, &errs)
			msg := string(m.Payload)
			if len(errs) > 0 {
				msg = errs[0].Message
			}
			return l.subscriptionError(token, msg)
		case "complete":
			conn.Close(websocket.StatusNormalClosure, "")
			return true, &permanentError{errors.New("服务端结束了订阅")}
		}
	}
}

// subscriptionError 处理订阅里报的错。Suwayomi 不在 connection_init 时拒绝无效令牌，
// 而是照常 ack，等订阅时才报 Unauthorized：这种情况作废令牌、续期后重连。
// 返回 acked=false，让重连照常退避，不会因为反复被拒而每秒重试。
func (l *Live) subscriptionError(token, msg string) (bool, error) {
	if strings.Contains(msg, "Unauthorized") {
		l.Tokens.Reject(token)
		return false, errors.New("订阅令牌失效")
	}
	return true, &permanentError{fmt.Errorf("订阅出错：%s", firstLine(msg))}
}

// 服务端错误消息会附带整段 Java 调用栈，只保留第一行。
func firstLine(s string) string {
	s, _, _ = strings.Cut(s, "\n")
	return strings.TrimRight(s, "\r")
}

func wsURL(base string) string {
	base = strings.TrimRight(base, "/")
	switch {
	case strings.HasPrefix(base, "https://"):
		base = "wss://" + strings.TrimPrefix(base, "https://")
	case strings.HasPrefix(base, "http://"):
		base = "ws://" + strings.TrimPrefix(base, "http://")
	}
	return base + "/api/graphql"
}

func or(d, def time.Duration) time.Duration {
	if d > 0 {
		return d
	}
	return def
}
