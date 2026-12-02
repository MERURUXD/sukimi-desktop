// Package localsnap 把上次从服务端取到的数据存在本机，下次打开先显示它，同时取最新的，到了再替换。
//
// 所有快照放在同一个目录里，每份记着服务端地址和数据格式版本，对不上就当没有。
// 登录、退出登录、换服务端时整个目录一起删（Drop），哪一种快照都不会漏删，不会把上一个账号的数据显示给下一个人。
//
// 存在后台队列（Go）里逐件进行；另外靠界面线程上领的 Ticket 定次序：Drop 之前领的存一律作罢，
// 不会把刚删掉的写回去；同一份快照晚领的存过以后（如退出前不经队列的同步存），早领的再到也不覆盖。
package localsnap

import (
	"bytes"
	"cmp"
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

const (
	ext       = ".json.gz"
	tmpPrefix = ".tmp-"
	// 没写完就退出留下的临时文件，过了这么久一定不是还在写的
	tmpStale = time.Hour
)

// Store 是快照目录。nil 表示不落盘（测试与演示模式），各方法都可在 nil 上调用。
type Store struct {
	root    string
	mu      sync.Mutex
	epoch   int
	seq     uint64
	written map[string]uint64 // 每份快照最后落盘的那次存领到的序号

	qmu     sync.Mutex
	queue   []func()
	running bool
}

// Go 把一件落盘的事排进后台队列，按调用先后逐件做：先排的存一定先落盘，
// 「读出来改一处再存回」也不会读到还没写下去的旧文件。
func (s *Store) Go(fn func()) {
	if s == nil {
		return
	}
	s.qmu.Lock()
	s.queue = append(s.queue, fn)
	if s.running {
		s.qmu.Unlock()
		return
	}
	s.running = true
	s.qmu.Unlock()
	go func() {
		for {
			s.qmu.Lock()
			if len(s.queue) == 0 {
				s.running = false
				s.qmu.Unlock()
				return
			}
			fn := s.queue[0]
			s.queue = s.queue[1:]
			s.qmu.Unlock()
			fn()
		}
	}()
}

// Ticket 在界面线程上领，交给后台的 Save / Remove。
type Ticket struct {
	epoch int
	seq   uint64
}

type file struct {
	Server  string          `json:"server"`
	Version string          `json:"version"`
	Data    json.RawMessage `json:"data"`
}

// Open 在 root 为空时返回 nil；目录延后到第一次写入时建立。
func Open(root string) *Store {
	if root == "" {
		return nil
	}
	return &Store{root: root, written: map[string]uint64{}}
}

// Ticket 领一张存取次序的票；nil 的 Store 返回零值，用不上。
func (s *Store) Ticket() Ticket {
	if s == nil {
		return Ticket{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seq++
	return Ticket{epoch: s.epoch, seq: s.seq}
}

// name 是相对路径（可带一层目录，如 "detail/12"），不带扩展名。
func (s *Store) path(name string) string { return filepath.Join(s.root, filepath.FromSlash(name)+ext) }

// Load 排在队列里读，排在它前面的存都落盘了才读，会等，不要在界面线程和 Go 的任务里调用。
// 只认服务端和版本都对得上的；读到后把修改时间刷成现在，Trim 据此判断最近用过。
func (s *Store) Load(name string, owner backend.Account, version string, v any) bool {
	if s == nil {
		return false
	}
	done := make(chan bool, 1)
	s.Go(func() { done <- s.load(name, owner, version, v) })
	return <-done
}

// Update 在队列里读出一份快照交给 change 改，change 返回真就按 t 存回去；读不到不调用 change。
func (s *Store) Update(t Ticket, name string, owner backend.Account, version string, v any, change func() bool) {
	if s == nil {
		return
	}
	s.Go(func() {
		if s.load(name, owner, version, v) && change() {
			s.Save(t, name, owner, version, v)
		}
	})
}

func (s *Store) load(name string, owner backend.Account, version string, v any) bool {
	server := owner.Key()
	if server == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.path(name)
	f, err := readFile(p)
	if err != nil || f.Server != server || f.Version != version || len(f.Data) == 0 {
		return false
	}
	if json.Unmarshal(f.Data, v) != nil {
		return false
	}
	now := time.Now()
	os.Chtimes(p, now, now)
	return true
}

func readFile(p string) (file, error) {
	var f file
	raw, err := os.Open(p)
	if err != nil {
		return f, err
	}
	defer raw.Close()
	z, err := gzip.NewReader(raw)
	if err != nil {
		return f, err
	}
	b, err := io.ReadAll(z)
	if err != nil {
		return f, err
	}
	return f, json.Unmarshal(b, &f)
}

// Save 在后台跑，t 是排队时领的票。
// 没查到账号（owner 无键）时不存。
func (s *Store) Save(t Ticket, name string, owner backend.Account, version string, v any) error {
	server := owner.Key()
	if s == nil || server == "" {
		return nil
	}
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	b, err := json.Marshal(file{Server: server, Version: version, Data: data})
	if err != nil {
		return err
	}
	var z bytes.Buffer
	w := gzip.NewWriter(&z)
	w.Write(b)
	if err := w.Close(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.current(t, name) {
		return nil
	}
	if err := writeAtomic(s.path(name), z.Bytes()); err != nil {
		return err
	}
	s.written[name] = t.seq
	return nil
}

// Remove 删掉一份快照，次序规则同 Save。
func (s *Store) Remove(t Ticket, name string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.current(t, name) {
		return
	}
	os.Remove(s.path(name))
	s.written[name] = t.seq
}

func (s *Store) current(t Ticket, name string) bool {
	return t.epoch == s.epoch && t.seq > s.written[name]
}

// Drop 删掉整个目录，之前领的票全部作废。
func (s *Store) Drop() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.epoch++
	clear(s.written)
	if err := os.RemoveAll(s.root); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// Trim 整理 dir 下的快照：keep 返回假的删掉；余下的总量超过 limit 时按最近读写从旧到新删到 limit 的 3/4，
// 留出余量免得每次都要删；顺带清掉过期的临时文件。只扫一遍目录，适合放后台跑。
func (s *Store) Trim(dir string, limit int64, keep func(name string) bool) {
	if s == nil {
		return
	}
	type entry struct {
		path string
		size int64
		mod  time.Time
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	entries, err := os.ReadDir(filepath.Join(s.root, dir))
	if err != nil {
		return
	}
	var files []entry
	var total int64
	now := time.Now()
	for _, d := range entries {
		if d.IsDir() {
			continue
		}
		p := filepath.Join(s.root, dir, d.Name())
		info, err := d.Info()
		if err != nil {
			continue
		}
		if strings.HasPrefix(d.Name(), tmpPrefix) {
			if now.Sub(info.ModTime()) > tmpStale {
				os.Remove(p)
			}
			continue
		}
		base, ok := strings.CutSuffix(d.Name(), ext)
		if !ok || !keep(base) {
			os.Remove(p)
			continue
		}
		files = append(files, entry{p, info.Size(), info.ModTime()})
		total += info.Size()
	}
	if total <= limit {
		return
	}
	slices.SortFunc(files, func(x, y entry) int { return cmp.Compare(x.mod.UnixNano(), y.mod.UnixNano()) })
	for _, f := range files {
		if total <= limit*3/4 {
			break
		}
		if os.Remove(f.path) == nil {
			total -= f.size
		}
	}
}

// writeAtomic 先写临时文件再改名，读的一方不会读到半截文件。
func writeAtomic(path string, b []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, tmpPrefix+"*")
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		os.Remove(f.Name())
	}
	return err
}
