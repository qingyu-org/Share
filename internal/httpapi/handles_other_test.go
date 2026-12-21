//go:build !windows && !linux

package httpapi_test

import "testing"

func measureOpenFileHandles(t *testing.T, _ string) int {
	t.Helper()
	t.Skip("open file handle measurement is not supported on this platform")
	return 0
}
