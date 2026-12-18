// Package widgetsnap writes snapshots for the macOS desktop widgets.
//
// The sandboxed extension does not use the network or access credentials.
// It reads widgets/ under the app's data directory through the read-only
// entitlement in widgets/Entitlements.plist; an App Group is not writable
// with ad-hoc signing. The main app writes:
//
//	widgets/<kind>.json            one snapshot per WidgetKit kind
//	widgets/covers/<kind>/<name>   the covers referenced by that kind
//
// A missing snapshot is shown as signed out. Keep the JSON schema and
// widgets/Sources/Snapshot.swift in sync, and bump Version for a format change.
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

// Version is the snapshot schema version. The extension shows an unsupported
// version as signed out.
const Version = 1

// DirName must match the path covered by the extension's read-only entitlement.
const DirName = "widgets"

type Kind string

const Continue Kind = "continue"

type Status string

const (
	OK Status = "ok"
	// Offline means the server is unavailable; the previous snapshot remains.
	Offline Status = "offline"
)

type Head struct {
	Version   int    `json:"v"`
	Account   string `json:"acct"`
	UpdatedAt int64  `json:"updatedAt"` // Unix seconds
	Status    Status `json:"status"`    // Set by Store at publication, not by callers.
	Lang      string `json:"lang"`      // The widget uses the app language, not its system locale.
}

// Store serializes snapshot publication after the covers have been prepared.
// Stamp rejects out-of-order writes, Clear invalidates old-account writes,
// and Write uses the current status rather than the status at preparation time.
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

// Stamp reserves a write for kind. Pass the returned stamp to Write.
// A newer stamp for the same kind or a call to Clear invalidates it.
func (s *Store) Stamp(kind Kind) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seq++
	s.latest[kind] = s.seq
	return s.seq
}

type Picture struct {
	// Name is a stable filename. Give blurred and unblurred versions different
	// names: an existing cover with the same name is reused as-is.
	Name  string
	Image image.Image
	Blur  bool // Blur newly written covers for sensitive content.
}

// Thumb is the maximum cover height in pixels, sized for the large widget at 2x.
const Thumb = 360

// Write adds missing covers and atomically replaces kind's JSON before
// attempting to remove unused covers. An invalidated stamp returns false
// without writing.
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
			return false, fmt.Errorf("widgetsnap: invalid cover filename %q", p.Name)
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

// SetStatus changes the status of current and future snapshots without
// discarding their content. An unchanged status returns false.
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

// Clear removes snapshots and covers and invalidates pending writes, e.g. on logout.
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

// thumbnail scales a cover to Thumb height. For blur, downscale to roughly a dozen pixels before enlarging so details are obscured.
func thumbnail(img image.Image, blur bool) image.Image {
	b := img.Bounds()
	h := min(Thumb, b.Dy())
	w := max(1, b.Dx()*h/b.Dy())
	if blur {
		tiny := image.NewRGBA(image.Rect(0, 0, 12, max(1, 12*b.Dy()/b.Dx())))
		xdraw.CatmullRom.Scale(tiny, tiny.Bounds(), img, b, xdraw.Src, nil) // Average pixels by area rather than sampling, to avoid aliasing.
		img, b = tiny, tiny.Bounds()
	}
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	xdraw.CatmullRom.Scale(out, out.Bounds(), img, b, xdraw.Src, nil)
	return out
}
