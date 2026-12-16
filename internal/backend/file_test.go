package backend

import (
	"bytes"
	"errors"
	"io"
	"testing"
)

func TestReadFileStopsAtLimit(t *testing.T) {
	if b, err := ReadFile(bytes.NewReader(make([]byte, MaxFileBytes))); err != nil || len(b) != MaxFileBytes {
		t.Fatalf("正好到上限应读完：%d, %v", len(b), err)
	}
	if _, err := ReadFile(bytes.NewReader(make([]byte, MaxFileBytes+1))); !errors.Is(err, ErrFileTooLarge) {
		t.Fatalf("超过上限应报 ErrFileTooLarge，得到 %v", err)
	}
}

func TestLimitBodyStopsAtLimit(t *testing.T) {
	read := func(n int) ([]byte, error) {
		return io.ReadAll(LimitBody(io.NopCloser(bytes.NewReader(make([]byte, n)))))
	}
	if b, err := read(MaxResponseBytes); err != nil || len(b) != MaxResponseBytes {
		t.Fatalf("正好到上限应读完：%d, %v", len(b), err)
	}
	if b, err := read(MaxResponseBytes + 1); !errors.Is(err, ErrResponseTooLarge) || len(b) != MaxResponseBytes {
		t.Fatalf("超过上限应读出上限字节后报 ErrResponseTooLarge，得到 %d, %v", len(b), err)
	}
	// 文件经过受限的响应体时仍报文件过大
	if _, err := ReadFile(LimitBody(io.NopCloser(bytes.NewReader(make([]byte, MaxFileBytes+1))))); !errors.Is(err, ErrFileTooLarge) {
		t.Fatalf("受限响应体里的超大文件应报 ErrFileTooLarge，得到 %v", err)
	}
}
