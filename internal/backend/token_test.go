package backend

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
)

func TestFileTokens(t *testing.T) {
	f := FileTokens{Path: filepath.Join(t.TempDir(), "sub", "refresh-token")}
	if _, err := f.Load(); !errors.Is(err, ErrNoToken) {
		t.Fatalf("没有文件时返回 %v", err)
	}
	// 虚构的令牌，长度接近真服务端的 JWT
	token := "eyJhbGciOiJIUzI1NiJ9." + string(bytes.Repeat([]byte("x"), 600)) + ".sig"
	if err := f.Save(token); errors.Is(err, errors.ErrUnsupported) {
		t.Skip("本系统没有令牌加密（只做 Windows 与 macOS）")
	} else if err != nil {
		t.Fatal(err)
	}
	sealed, _ := os.ReadFile(f.Path)
	if bytes.Contains(sealed, []byte("eyJhbGciOiJIUzI1NiJ9")) {
		t.Error("文件里是明文令牌")
	}
	if got, err := f.Load(); err != nil || got != token {
		t.Errorf("读回 %d 字节，%v", len(got), err)
	}
	if err := f.Clear(); err != nil {
		t.Fatal(err)
	}
	if err := f.Clear(); err != nil {
		t.Errorf("重复删除：%v", err)
	}
	if _, err := f.Load(); !errors.Is(err, ErrNoToken) {
		t.Errorf("删除后返回 %v", err)
	}
}

func TestFileTokensCorruptMeansSignedOut(t *testing.T) {
	f := FileTokens{Path: filepath.Join(t.TempDir(), "refresh-token")}
	os.WriteFile(f.Path, []byte("不是加密过的内容"), 0o600)
	if _, err := f.Load(); !errors.Is(err, ErrNoToken) {
		t.Errorf("文件损坏时返回 %v，应当作没登录", err)
	}
}

// 地址与实例都对上才是同一槽：同一地址换了实例、别的地址冒用同一实例，都拿不到原来的令牌。
func TestKeyringSlots(t *testing.T) {
	ring := FileKeyring{Dir: t.TempDir()}
	a := Instance{Kind: Shiki, ID: "inst-a"}
	if ring.Path("http://a", a) != ring.Path("http://a", a) {
		t.Fatal("同一槽的路径不稳定")
	}
	for _, other := range []string{ring.Path("http://a", Instance{Kind: Shiki, ID: "inst-b"}), ring.Path("http://b", a)} {
		if other == ring.Path("http://a", a) {
			t.Fatal("不同的服务端落在同一槽")
		}
	}
	mem := &MemoryKeyring{}
	mem.For("http://a", a).Save("t")
	if _, err := mem.For("http://b", a).Load(); err == nil {
		t.Fatal("别的地址取到了令牌")
	}
}

// 同一槽的几次保存同时写（换服务端又切回来时，旧会话晚到的续期和新会话的登录）：
// 每次都要成功，文件里留下的是其中完整的一份，不能拼出一份解不开的令牌，也不留临时文件。
func TestTokenFileWritesDoNotInterleave(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tokens", "slot")
	var payloads [][]byte
	for i := range 16 {
		payloads = append(payloads, bytes.Repeat([]byte{byte('a' + i)}, 4096+i*997))
	}
	for range 20 {
		var wg sync.WaitGroup
		errs := make([]error, len(payloads))
		for i, p := range payloads {
			wg.Go(func() { errs[i] = writeTokenFile(path, p) })
		}
		wg.Wait()
		if err := errors.Join(errs...); err != nil {
			t.Fatalf("同时保存有失败的：%v", err)
		}
		got, err := os.ReadFile(path)
		if err != nil || !slices.ContainsFunc(payloads, func(p []byte) bool { return bytes.Equal(p, got) }) {
			t.Fatalf("文件不是任何一次写的完整内容：%d 字节，%v", len(got), err)
		}
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(path), "*.tmp")); len(left) != 0 {
		t.Fatalf("留下了临时文件：%v", left)
	}
}

// 同一槽后来又开了会话：先前取的那份不能删、不能写新会话的令牌，只有最新的那份能。
func TestOnlyNewestSlotHandleWritesToken(t *testing.T) {
	ring := FileKeyring{Dir: t.TempDir()}
	inst := Instance{Kind: Shiki, ID: "inst-a"}
	old := ring.For("http://a", inst)
	fresh := ring.For("http://a", inst)
	path := ring.Path("http://a", inst)
	// 新会话存下的令牌（直接写加密后的字节，不依赖本系统有没有令牌加密）
	if err := writeTokenFile(path, []byte("新会话的令牌")); err != nil {
		t.Fatal(err)
	}
	if err := old.Clear(); err != nil {
		t.Fatalf("旧会话删令牌报错：%v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("旧会话的续期被拒，删掉了新会话的令牌：%v", err)
	}
	if err := old.Save("旧会话续期换来的"); !errors.Is(err, ErrTokenSlotTaken) {
		t.Fatalf("旧会话还能写这一槽：%v", err)
	}
	if b, _ := os.ReadFile(path); string(b) != "新会话的令牌" {
		t.Fatalf("新会话的令牌被改成了 %q", b)
	}
	if err := fresh.Clear(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("新会话退出登录没删掉令牌：%v", err)
	}
}
