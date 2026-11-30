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
	if err := f.Save(token); err != nil {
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
	os.WriteFile(f.Path, []byte("不是 DPAPI 加密的内容"), 0o600)
	if _, err := f.Load(); !errors.Is(err, ErrNoToken) {
		t.Errorf("文件损坏时返回 %v，应当作没登录", err)
	}
}
