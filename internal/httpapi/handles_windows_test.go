//go:build windows

package httpapi_test

import (
	"syscall"
	"testing"
	"unsafe"
)

func measureOpenFileHandles(t *testing.T, _ string) int {
	t.Helper()
	proc := syscall.NewLazyDLL("kernel32.dll").NewProc("GetProcessHandleCount")
	current, err := syscall.GetCurrentProcess()
	if err != nil {
		t.Skipf("GetCurrentProcess unavailable: %v", err)
	}
	var count uint32
	ok, _, callErr := proc.Call(uintptr(current), uintptr(unsafe.Pointer(&count)))
	if ok == 0 {
		t.Skipf("GetProcessHandleCount unavailable: %v", callErr)
	}
	return int(count)
}
