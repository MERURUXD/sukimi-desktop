package backend

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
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
