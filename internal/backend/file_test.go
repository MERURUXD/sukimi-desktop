package backend

import (
	"bytes"
	"errors"
	"io"
	"testing"
)

func TestReadFileStopsAtLimit(t *testing.T) {
	if b, err := ReadFile(bytes.NewReader(make([]byte, MaxFileBytes))); err != nil || len(b) != MaxFileBytes {
		t.Fatalf("a file exactly at the limit should be read fully: %d, %v", len(b), err)
	}
	if _, err := ReadFile(bytes.NewReader(make([]byte, MaxFileBytes+1))); !errors.Is(err, ErrFileTooLarge) {
		t.Fatalf("above the limit, want ErrFileTooLarge; got %v", err)
	}
}

func TestLimitBodyStopsAtLimit(t *testing.T) {
	read := func(n int) ([]byte, error) {
		return io.ReadAll(LimitBody(io.NopCloser(bytes.NewReader(make([]byte, n)))))
	}
	if b, err := read(MaxResponseBytes); err != nil || len(b) != MaxResponseBytes {
		t.Fatalf("a file exactly at the limit should be read fully: %d, %v", len(b), err)
	}
	if b, err := read(MaxResponseBytes + 1); !errors.Is(err, ErrResponseTooLarge) || len(b) != MaxResponseBytes {
		t.Fatalf("above the limit, read up to the limit then return ErrResponseTooLarge; got %d, %v", len(b), err)
	}
	// An oversized file still produces the file-specific error when read through a limited body.
	if _, err := ReadFile(LimitBody(io.NopCloser(bytes.NewReader(make([]byte, MaxFileBytes+1))))); !errors.Is(err, ErrFileTooLarge) {
		t.Fatalf("an oversized file in a bounded response should return ErrFileTooLarge; got %v", err)
	}
}
