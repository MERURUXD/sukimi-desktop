package backend

import (
	"syscall"
	"unsafe"
)

var (
	crypt32           = syscall.NewLazyDLL("crypt32.dll")
	procProtectData   = crypt32.NewProc("CryptProtectData")
	procUnprotectData = crypt32.NewProc("CryptUnprotectData")
	procLocalFree     = syscall.NewLazyDLL("kernel32.dll").NewProc("LocalFree")
	dpapiEntropy      = []byte("io.github.meruruxd.sukimi")
	cryptprotectNoUI  = 0x1
)

type dataBlob struct {
	size uint32
	data *byte
}

func blobOf(b []byte) *dataBlob {
	if len(b) == 0 {
		return &dataBlob{}
	}
	return &dataBlob{size: uint32(len(b)), data: &b[0]}
}

// protect uses DPAPI for the current Windows user and supplies application-specific entropy.
func protect(plain []byte) ([]byte, error) {
	var out dataBlob
	r, _, err := procProtectData.Call(
		uintptr(unsafe.Pointer(blobOf(plain))), 0,
		uintptr(unsafe.Pointer(blobOf(dpapiEntropy))), 0, 0,
		uintptr(cryptprotectNoUI), uintptr(unsafe.Pointer(&out)))
	if r == 0 {
		return nil, err
	}
	return takeBlob(out), nil
}

func unprotect(sealed []byte) ([]byte, error) {
	var out dataBlob
	r, _, err := procUnprotectData.Call(
		uintptr(unsafe.Pointer(blobOf(sealed))), 0,
		uintptr(unsafe.Pointer(blobOf(dpapiEntropy))), 0, 0,
		uintptr(cryptprotectNoUI), uintptr(unsafe.Pointer(&out)))
	if r == 0 {
		return nil, err
	}
	return takeBlob(out), nil
}

func takeBlob(b dataBlob) []byte {
	defer procLocalFree.Call(uintptr(unsafe.Pointer(b.data)))
	return append([]byte(nil), unsafe.Slice(b.data, b.size)...)
}
