//go:build linux

package httpapi_test

import (
	"os"
	"path/filepath"
	"testing"
)

func measureOpenFileHandles(t *testing.T, target string) int {
	t.Helper()
	entries, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		t.Skipf("/proc/self/fd unavailable: %v", err)
	}
	resolved := target
	if real, err := filepath.EvalSymlinks(target); err == nil {
		resolved = real
	}
	count := 0
	for _, entry := range entries {
		link, err := os.Readlink(filepath.Join("/proc/self/fd", entry.Name()))
		if err == nil && (link == resolved || link == target) {
			count++
		}
	}
	return count
}
