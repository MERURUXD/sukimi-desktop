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

// AccessTokens supplies tokens to subscriptions. Reject reports a rejected token so the next connection can obtain a fresh one.
type AccessTokens interface {
	AccessToken(ctx context.Context) (string, error) // Return "" for a server without authentication.
	Reject(token string)
}

// Live maintains a graphql-transport-ws subscription with automatic reconnects and periodic heartbeats.
// Fetch a token for each connection: the server only receives the connection token during connection_init, so a reconnect must use refreshed credentials.
// The genqlient subscription client does not send heartbeats, reconnect, or refresh its fixed token, so this layer handles those jobs.
type Live struct {
	URL    string // The server's HTTP(S) base URL, shared with regular requests.
	Tokens AccessTokens
	// OnState is optional. Like onData, it runs in the background; it reports connection_ack and disconnects treated as acknowledged.
	OnState func(connected bool)

	// Zero settings use defaults; tests can shorten them.
	PingEvery    time.Duration
	ReadTimeout  time.Duration
	RetryInitial time.Duration
	RetryMax     time.Duration
}

const (
	defaultPingEvery   = 15 * time.Second // Match the web client's graphql-ws keepAlive interval.
	defaultReadTimeout = 45 * time.Second // Treat three unanswered heartbeats as a lost connection.
	defaultRetryInit   = time.Second
	defaultRetryMax    = 30 * time.Second
	// Protocol close code for authentication rejected during connection_init.
	closeUnauthorized = 4401
	closeForbidden    = 4403
)

// Subscribe reconnects until ctx is canceled or a permanent error occurs. onData runs in the background.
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
			// Do not log routine network reconnects. A malformed server frame suggests a protocol mismatch that reconnecting is unlikely to fix.
			log.Printf("Live subscription error: %v; reconnecting", err)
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

// errMalformedFrame identifies an undecodable server frame without including its contents, which could contain credentials.
var errMalformedFrame = errors.New("malformed subscription message")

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
	// Download queue events can exceed the default 32 KB limit.
	conn.SetReadLimit(8 << 20)

	send := func(m wsMessage) error {
		b, _ := json.Marshal(m)
		wctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		return conn.Write(wctx, websocket.MessageText, b)
	}

	init := wsMessage{Type: "connection_init"}
	if token != "" {
		// The server expects the bare token in payload.Authorization, without "Bearer ".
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
			return wsMessage{}, fmt.Errorf("%w: %w", errMalformedFrame, err)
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
				return true, fmt.Errorf("%w: %w", errMalformedFrame, err)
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
			return true, &permanentError{errors.New("server ended the subscription")}
		}
	}
}

// subscriptionError handles errors delivered after subscription. Suwayomi can acknowledge connection_init even with an invalid token,
// then report Unauthorized when subscribing. Invalidate the token and reconnect after refresh.
// Return acked=false even after a wire ACK so repeated authentication failures keep their reconnect backoff.
func (l *Live) subscriptionError(token, msg string) (bool, error) {
	if strings.Contains(msg, "Unauthorized") {
		l.Tokens.Reject(token)
		return false, errors.New("subscription token is invalid")
	}
	return true, &permanentError{fmt.Errorf("subscription error: %s", firstLine(msg))}
}

// The server can attach a Java stack trace; keep only the first line.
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
