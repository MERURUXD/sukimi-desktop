package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const memPipeBufSize = 64 << 10

var (
	memServerOnce sync.Once
	memServerSeq  atomic.Uint32
	memListeners  sync.Map // addr string -> *memListener
)

func isMemServerAddr(addr string) bool {
	return strings.HasPrefix(addr, "127.0.0.") && !strings.HasPrefix(addr, "127.0.0.1:")
}

func installMemServerTransport() {
	memServerOnce.Do(func() {
		tr, ok := http.DefaultTransport.(*http.Transport)
		if !ok {
			return
		}
		tr.MaxIdleConns = 128
		tr.MaxIdleConnsPerHost = 16
		origDial := tr.DialContext
		if origDial == nil {
			d := &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}
			origDial = d.DialContext
		}
		tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
			if isMemServerAddr(addr) {
				v, ok := memListeners.Load(addr)
				if !ok {
					return nil, &net.OpError{
						Op:   "dial",
						Net:  network,
						Addr: memAddr(addr),
						Err:  errors.New("connect: connection refused"),
					}
				}
				return v.(*memListener).dial(ctx)
			}
			return origDial(ctx, network, addr)
		}
	})
}

// startMemServer starts a per-test httptest.Server over an in-memory buffered
// listener on a unique loopback address (127.0.0.2:<port>). Each test gets its
// own isolated server and address while avoiding kernel TCP sockets and
// macOS TIME_WAIT ephemeral port exhaustion across fast parallel runs.
func startMemServer(t *testing.T, handler http.Handler) string {
	t.Helper()
	installMemServerTransport()
	ln, url := newMemServer(handler)
	t.Cleanup(ln)
	return url
}

// newMemServer starts an in-memory httptest.Server and returns its close
// callback and base URL.
func newMemServer(handler http.Handler) (func(), string) {
	installMemServerTransport()
	seq := memServerSeq.Add(1)
	// Use 127.0.0.2+ (valid loopback per net.IP.IsLoopback) so it never collides
	// with real 127.0.0.1 servers and keeps the same 127.0.0.x text prefix.
	const portSpan = 40000
	hostOctet := 2 + ((seq - 1) / portSpan)
	port := 20000 + ((seq - 1) % portSpan)
	addr := fmt.Sprintf("127.0.0.%d:%d", hostOctet, port)
	ln := &memListener{
		addr:   memAddr(addr),
		conns:  make(chan net.Conn, 64),
		closed: make(chan struct{}),
	}
	memListeners.Store(addr, ln)
	srv := httptest.NewUnstartedServer(handler)
	srv.Listener = ln
	srv.Start()
	closeFn := func() {
		memListeners.Delete(addr)
		srv.Close()
	}
	return closeFn, srv.URL
}

type memAddr string

func (a memAddr) Network() string { return "tcp" }
func (a memAddr) String() string  { return string(a) }

type memListener struct {
	addr      memAddr
	conns     chan net.Conn
	closed    chan struct{}
	closeOnce sync.Once
}

func (l *memListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *memListener) Close() error {
	l.closeOnce.Do(func() { close(l.closed) })
	return nil
}

func (l *memListener) Addr() net.Addr { return l.addr }

func (l *memListener) dial(ctx context.Context) (net.Conn, error) {
	client, server := newMemConnPair(l.addr)
	select {
	case <-l.closed:
		_ = client.Close()
		_ = server.Close()
		return nil, &net.OpError{Op: "dial", Net: "tcp", Addr: l.addr, Err: errors.New("connect: connection refused")}
	case <-ctx.Done():
		_ = client.Close()
		_ = server.Close()
		return nil, ctx.Err()
	case l.conns <- server:
		return client, nil
	}
}

type pipeDeadline struct {
	mu     sync.Mutex
	timer  *time.Timer
	cancel chan struct{}
}

func newPipeDeadline() pipeDeadline {
	return pipeDeadline{cancel: make(chan struct{})}
}

func (d *pipeDeadline) set(t time.Time) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.timer != nil {
		d.timer.Stop()
		d.timer = nil
	}
	closed := isClosedChan(d.cancel)
	if t.IsZero() {
		if closed {
			d.cancel = make(chan struct{})
		}
		return
	}
	dur := time.Until(t)
	if dur <= 0 {
		if !closed {
			close(d.cancel)
		}
		return
	}
	if closed {
		d.cancel = make(chan struct{})
	}
	ch := d.cancel
	d.timer = time.AfterFunc(dur, func() {
		d.mu.Lock()
		if d.cancel == ch && !isClosedChan(ch) {
			close(ch)
		}
		d.mu.Unlock()
	})
}

func (d *pipeDeadline) stop() {
	d.mu.Lock()
	if d.timer != nil {
		d.timer.Stop()
		d.timer = nil
	}
	d.mu.Unlock()
}

func (d *pipeDeadline) wait() chan struct{} {
	d.mu.Lock()
	ch := d.cancel
	d.mu.Unlock()
	return ch
}

func isClosedChan(ch chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

func signalChan(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

type memPipe struct {
	mu      sync.Mutex
	buf     []byte
	rClosed bool
	wClosed bool
	dataCh  chan struct{}
	spaceCh chan struct{}
	rDone   chan struct{}
	wDone   chan struct{}
}

func newMemPipe() *memPipe {
	return &memPipe{
		dataCh:  make(chan struct{}, 1),
		spaceCh: make(chan struct{}, 1),
		rDone:   make(chan struct{}),
		wDone:   make(chan struct{}),
	}
}

func (mp *memPipe) closeRead() {
	mp.mu.Lock()
	if !mp.rClosed {
		mp.rClosed = true
		close(mp.rDone)
	}
	mp.mu.Unlock()
}

func (mp *memPipe) closeWrite() {
	mp.mu.Lock()
	if !mp.wClosed {
		mp.wClosed = true
		close(mp.wDone)
	}
	mp.mu.Unlock()
}

func (mp *memPipe) read(p []byte, rd *pipeDeadline) (int, error) {
	for {
		if isClosedChan(rd.wait()) {
			return 0, os.ErrDeadlineExceeded
		}
		mp.mu.Lock()
		if len(mp.buf) > 0 {
			n := copy(p, mp.buf)
			if n == len(mp.buf) {
				mp.buf = mp.buf[:0]
			} else {
				mp.buf = append(mp.buf[:0], mp.buf[n:]...)
			}
			mp.mu.Unlock()
			signalChan(mp.spaceCh)
			return n, nil
		}
		if mp.rClosed {
			mp.mu.Unlock()
			return 0, net.ErrClosed
		}
		if mp.wClosed {
			mp.mu.Unlock()
			return 0, io.EOF
		}
		if len(p) == 0 {
			mp.mu.Unlock()
			return 0, nil
		}
		mp.mu.Unlock()
		select {
		case <-mp.dataCh:
		case <-mp.rDone:
			return 0, net.ErrClosed
		case <-mp.wDone:
		case <-rd.wait():
			return 0, os.ErrDeadlineExceeded
		}
	}
}

func (mp *memPipe) write(p []byte, wd *pipeDeadline) (int, error) {
	if len(p) == 0 {
		if isClosedChan(wd.wait()) {
			return 0, os.ErrDeadlineExceeded
		}
		mp.mu.Lock()
		defer mp.mu.Unlock()
		if mp.wClosed {
			return 0, net.ErrClosed
		}
		if mp.rClosed {
			return 0, io.ErrClosedPipe
		}
		return 0, nil
	}
	written := 0
	for written < len(p) {
		if isClosedChan(wd.wait()) {
			return written, os.ErrDeadlineExceeded
		}
		mp.mu.Lock()
		if mp.wClosed {
			mp.mu.Unlock()
			return written, net.ErrClosed
		}
		if mp.rClosed {
			mp.mu.Unlock()
			return written, io.ErrClosedPipe
		}
		avail := memPipeBufSize - len(mp.buf)
		if avail > 0 {
			n := min(avail, len(p)-written)
			mp.buf = append(mp.buf, p[written:written+n]...)
			written += n
			mp.mu.Unlock()
			signalChan(mp.dataCh)
			continue
		}
		mp.mu.Unlock()
		select {
		case <-mp.spaceCh:
		case <-mp.wDone:
			return written, net.ErrClosed
		case <-mp.rDone:
			return written, io.ErrClosedPipe
		case <-wd.wait():
			return written, os.ErrDeadlineExceeded
		}
	}
	return written, nil
}

type memConn struct {
	r, w   *memPipe
	local  memAddr
	remote memAddr
	rd     pipeDeadline
	wd     pipeDeadline
}

func newMemConnPair(serverAddr memAddr) (net.Conn, net.Conn) {
	c2s := newMemPipe()
	s2c := newMemPipe()
	clientAddr := memAddr("127.0.0.2:0")
	client := &memConn{r: s2c, w: c2s, local: clientAddr, remote: serverAddr, rd: newPipeDeadline(), wd: newPipeDeadline()}
	server := &memConn{r: c2s, w: s2c, local: serverAddr, remote: clientAddr, rd: newPipeDeadline(), wd: newPipeDeadline()}
	return client, server
}

func (c *memConn) Read(p []byte) (int, error)         { return c.r.read(p, &c.rd) }
func (c *memConn) Write(p []byte) (int, error)        { return c.w.write(p, &c.wd) }
func (c *memConn) LocalAddr() net.Addr                { return c.local }
func (c *memConn) RemoteAddr() net.Addr               { return c.remote }
func (c *memConn) SetReadDeadline(t time.Time) error  { c.rd.set(t); return nil }
func (c *memConn) SetWriteDeadline(t time.Time) error { c.wd.set(t); return nil }
func (c *memConn) SetDeadline(t time.Time) error {
	c.rd.set(t)
	c.wd.set(t)
	return nil
}

func (c *memConn) Close() error {
	c.r.closeRead()
	c.w.closeWrite()
	c.rd.stop()
	c.wd.stop()
	return nil
}

func TestMemServerIsolationAndLargeBody(t *testing.T) {
	large := strings.Repeat("sukimi-mem-server-", 8000) // ~144 KiB (> memPipeBufSize)
	u := startMemServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		_, _ = w.Write(body)
	}))
	resp, err := http.Post(u+"/echo", "text/plain", strings.NewReader(large))
	if err != nil {
		t.Fatalf("POST failed: %v", err)
	}
	defer resp.Body.Close()
	got, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	if string(got) != large {
		t.Fatalf("echo mismatch: got %d bytes, want %d", len(got), len(large))
	}

	// Verify closed server refuses further requests immediately.
	closeFn, u2 := newMemServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	closeFn()
	if _, err := http.Get(u2); err == nil {
		t.Fatal("expected error dialing closed memServer")
	}
}
