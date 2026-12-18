package backend

import (
	"errors"
	"io"
)

// MaxFileBytes caps individual files fetched from the server, including covers, pages, and icons. It exceeds the size of typical long-strip pages.
// Do not buffer an oversized response in memory.
const MaxFileBytes = 64 << 20

// MaxResponseBytes limits ordinary GraphQL, REST, and file response bodies.
// Even typical large library listings fit within the common byte limit. ReadFile still reports ErrFileTooLarge for oversized files.
// Backup transfers and event streams have their own limits.
const MaxResponseBytes = MaxFileBytes

var (
	ErrFileTooLarge     = errors.New("server file is too large")
	ErrResponseTooLarge = errors.New("server response is too large")
)

// ReadFile reads r to EOF and returns ErrFileTooLarge if it exceeds MaxFileBytes.
func ReadFile(r io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, MaxFileBytes+1))
	if errors.Is(err, ErrResponseTooLarge) {
		return nil, ErrFileTooLarge
	}
	if err != nil {
		return nil, err
	}
	if len(data) > MaxFileBytes {
		return nil, ErrFileTooLarge
	}
	return data, nil
}

// LimitBody yields at most MaxResponseBytes bytes, then reports ErrResponseTooLarge if more data is available.
// JSON decoders can buffer an entire response, so enforce the limit on the body before decoding.
func LimitBody(body io.ReadCloser) io.ReadCloser {
	return &limitedBody{ReadCloser: body, left: MaxResponseBytes}
}

type limitedBody struct {
	io.ReadCloser
	left int64 // Bytes remaining; -1 means the limit was exceeded.
}

func (b *limitedBody) Read(p []byte) (int, error) {
	if b.left < 0 {
		return 0, ErrResponseTooLarge
	}
	// Probe one extra byte to distinguish exact EOF from an oversized body.
	if int64(len(p)) > b.left+1 {
		p = p[:b.left+1]
	}
	n, err := b.ReadCloser.Read(p)
	if int64(n) > b.left {
		n, b.left = int(b.left), -1
		return n, ErrResponseTooLarge
	}
	b.left -= int64(n)
	return n, err
}
