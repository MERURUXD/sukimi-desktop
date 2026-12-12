// Package widgetsnap 写给 macOS 桌面小组件读的快照。
//
// 小组件扩展在沙盒里，不联网、不碰凭据，只经只读例外读应用数据目录下的 widgets/
// （widgets/Entitlements.plist；临时签名下 App Group 写不进，例外不受签名影响）。
// 主程序把要显示的内容连同本地封面缩略图写在这里：
//
//	widgets/<kind>.json            每种小组件一份，kind 即 WidgetKit 的 kind
//	widgets/covers/<kind>/<name>   该小组件引用的封面，写完一份即清掉它不再引用的
//
// 没有快照文件即未登录。字段与 widgets/Sources/Snapshot.swift 一一对应，改格式时两边一起改并升 Version。
package widgetsnap

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"strings"
	"sync"

	xdraw "golang.org/x/image/draw"
)

// Version 是快照格式的版本；扩展读到不认识的版本按未登录显示。
const Version = 1

// DirName 是数据目录下快照所在的子目录，须与扩展只读例外里的路径一致。
const DirName = "widgets"

type Kind string

const Continue Kind = "continue"

type Status string

const (
	OK Status = "ok"
	// Offline：连不上服务端，内容是上次的。
	Offline Status = "offline"
)

type Head struct {
	Version   int    `json:"v"`
	Account   string `json:"acct"`
	UpdatedAt int64  `json:"updatedAt"` // Unix 秒
	Status    Status `json:"status"`    // 由 Store 按落盘时的状态填，调用方不填
	Lang      string `json:"lang"`      // 应用界面的语言，小组件跟它而不跟系统
}

// Store 是快照目录。快照在后台备好封面后才写，先后顺序与状态在锁里定：
// 晚到的旧快照不盖新的（Stamp），清空后不再写回旧账号的（Clear），状态按落盘时的填（SetStatus）。
type Store struct {
	dir    string
	mu     sync.Mutex
	status Status
	seq    int64
	latest map[Kind]int64
}

func Open(dataDir string) *Store {
	return &Store{dir: filepath.Join(dataDir, DirName), status: OK, latest: map[Kind]int64{}}
}

// Stamp 记下要为 kind 写一份新快照，返回的号交给 Write；之后再 Stamp 或 Clear，这个号的 Write 就不落盘。
func (s *Store) Stamp(kind Kind) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seq++
	s.latest[kind] = s.seq
	return s.seq
}

type Picture struct {
	Name  string // 文件名，同一张图同一个名字，已有就不重写
	Image image.Image
	Blur  bool // 敏感作品：只写模糊后的
}

// Thumb 是封面缩略图的高（像素），够大号小组件 2 倍屏上最大的封面。
const Thumb = 360

// Write 原子地写下 kind 的快照及其封面（先写临时文件再换名，扩展读不到半份），
// 随后删掉这份快照不再引用的封面。stamp 已被更新的 Stamp 或 Clear 作废时不写，返回 false。
func (s *Store) Write(kind Kind, stamp int64, head Head, data any, pics []Picture) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.latest[kind] != stamp {
		return false, nil
	}
	covers := filepath.Join(s.dir, "covers", string(kind))
	if err := os.MkdirAll(covers, 0o755); err != nil {
		return false, err
	}
	keep := map[string]bool{}
	for _, p := range pics {
		if !validName(p.Name) {
			return false, fmt.Errorf("widgetsnap: 封面文件名 %q 不合法", p.Name)
		}
		keep[p.Name] = true
		path := filepath.Join(covers, p.Name)
		if _, err := os.Stat(path); err == nil {
			continue
		}
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, thumbnail(p.Image, p.Blur), &jpeg.Options{Quality: 85}); err != nil {
			return false, err
		}
		if err := writeAtomic(path, buf.Bytes()); err != nil {
			return false, err
		}
	}
	head.Version, head.Status = Version, s.status
	raw, err := json.Marshal(struct {
		Head
		Data any `json:"data"`
	}{head, data})
	if err != nil {
		return false, err
	}
	if err := writeAtomic(filepath.Join(s.dir, string(kind)+".json"), raw); err != nil {
		return false, err
	}
	entries, err := os.ReadDir(covers)
	if err != nil {
		return true, err
	}
	for _, e := range entries {
		if !keep[e.Name()] {
			os.Remove(filepath.Join(covers, e.Name()))
		}
	}
	return true, nil
}

// SetStatus 改各份快照的状态（如连不上服务端），内容留着上次的；之后写的快照也按它填。状态没变时返回 false。
func (s *Store) SetStatus(status Status) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.status == status {
		return false, nil
	}
	s.status = status
	paths, err := filepath.Glob(filepath.Join(s.dir, "*.json"))
	if err != nil {
		return true, err
	}
	var errs []error
	for _, p := range paths {
		raw, err := os.ReadFile(p)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		var doc map[string]json.RawMessage
		if err := json.Unmarshal(raw, &doc); err != nil {
			errs = append(errs, err)
			continue
		}
		doc["status"], _ = json.Marshal(status)
		raw, _ = json.Marshal(doc)
		errs = append(errs, writeAtomic(p, raw))
	}
	return true, errors.Join(errs...)
}

// Clear 删掉全部快照与封面（退出登录），并作废还没落盘的。
func (s *Store) Clear() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	clear(s.latest)
	return os.RemoveAll(s.dir)
}

func validName(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.ContainsAny(name, `/\`)
}

func writeAtomic(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	_, werr := f.Write(data)
	if err := errors.Join(werr, f.Close()); err != nil {
		os.Remove(f.Name())
		return err
	}
	if err := os.Rename(f.Name(), path); err != nil {
		os.Remove(f.Name())
		return err
	}
	return nil
}

// thumbnail 把封面缩到 Thumb 高；blur 时先缩成十几像素再放大，细节不可辨认。
func thumbnail(img image.Image, blur bool) image.Image {
	b := img.Bounds()
	h := min(Thumb, b.Dy())
	w := max(1, b.Dx()*h/b.Dy())
	if blur {
		tiny := image.NewRGBA(image.Rect(0, 0, 12, max(1, 12*b.Dy()/b.Dx())))
		xdraw.CatmullRom.Scale(tiny, tiny.Bounds(), img, b, xdraw.Src, nil) // 按区域平均，不是取样：格子不会混叠出来
		img, b = tiny, tiny.Bounds()
	}
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	xdraw.CatmullRom.Scale(out, out.Bounds(), img, b, xdraw.Src, nil)
	return out
}
