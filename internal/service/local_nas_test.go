package service

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func createSymlinkOrSkip(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symlink creation unavailable on this Windows host: %v", err)
		}
		t.Fatalf("create symlink %s -> %s: %v", link, target, err)
	}
}

func relativeTarget(t *testing.T, link, target string) string {
	t.Helper()
	rel, err := filepath.Rel(filepath.Dir(link), target)
	if err != nil {
		t.Fatal(err)
	}
	return rel
}

func TestLocalShareRejectsSymlinkEscapes(t *testing.T) {
	app := newTaskTestApp(t)
	root := app.LocalRoot()
	outside := t.TempDir()
	outsideFile := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(outsideFile, []byte("outside-secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	outsideDir := filepath.Join(outside, "dir")
	if err := os.MkdirAll(outsideDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outsideDir, "nested.txt"), []byte("nested-secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "docs", "ok.txt"), []byte("inside"), 0o644); err != nil {
		t.Fatal(err)
	}
	fileLink := filepath.Join(root, "leak.txt")
	createSymlinkOrSkip(t, relativeTarget(t, fileLink, outsideFile), fileLink)
	dirLink := filepath.Join(root, "leakdir")
	createSymlinkOrSkip(t, relativeTarget(t, dirLink, outsideDir), dirLink)
	// A relative link that stays inside root remains usable through os.Root.
	inRootLink := filepath.Join(root, "docs", "alias.txt")
	createSymlinkOrSkip(t, "ok.txt", inRootLink)

	if _, err := app.ShareLocalFile("leak.txt", 1, "day"); err == nil {
		t.Fatal("ShareLocalFile allowed a symlink outside data/local")
	}
	if _, err := app.ShareLocalFile("leakdir/nested.txt", 1, "day"); err == nil {
		t.Fatal("ShareLocalFile allowed a path through a symlink outside data/local")
	}
	if _, err := app.DeleteLocalFile("leak.txt"); err == nil {
		t.Fatal("DeleteLocalFile allowed a symlink outside data/local")
	}
	if _, err := app.DeleteLocalFile("leakdir/nested.txt"); err == nil {
		t.Fatal("DeleteLocalFile allowed a path through a symlink outside data/local")
	}
	if _, err := os.Stat(outsideFile); err != nil {
		t.Fatalf("outside file was touched: %v", err)
	}
	if _, err := os.Stat(filepath.Join(outsideDir, "nested.txt")); err != nil {
		t.Fatalf("nested outside file was touched: %v", err)
	}

	listing, err := app.ListLocalFiles("")
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range listing["items"].([]map[string]any) {
		name, _ := raw["name"].(string)
		if name == "leak.txt" || name == "leakdir" {
			t.Fatalf("listing exposed symlink escape entry: %v", raw)
		}
	}
	if _, err := app.ListLocalFiles("leakdir"); err == nil {
		t.Fatal("ListLocalFiles followed a directory symlink outside data/local")
	}

	// A link that stays inside data/local is allowed.
	share, err := app.ShareLocalFile("docs/alias.txt", 1, "day")
	if err != nil {
		t.Fatalf("in-root symlink share failed: %v", err)
	}
	code, _ := share["code"].(string)
	fc, err := app.Store.GetFileByCode(code)
	if err != nil || fc == nil {
		t.Fatalf("load in-root share: %v", err)
	}
	dl, err := app.buildLocalRefDownload(fc)
	if err != nil {
		t.Fatalf("in-root symlink download failed: %v", err)
	}
	got, rerr := io.ReadAll(dl.File)
	_ = dl.File.Close()
	if rerr != nil || string(got) != "inside" {
		t.Fatalf("in-root symlink download = %q, err=%v", got, rerr)
	}
}

func TestLocalShareTargetChangedToOutsideSymlinkIsRejectedOnDownload(t *testing.T) {
	app := newTaskTestApp(t)
	root := app.LocalRoot()
	if err := os.MkdirAll(filepath.Join(root, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(root, "docs", "mutable.txt")
	if err := os.WriteFile(target, []byte("safe-content"), 0o644); err != nil {
		t.Fatal(err)
	}
	share, err := app.ShareLocalFile("docs/mutable.txt", 1, "day")
	if err != nil {
		t.Fatal(err)
	}
	code, _ := share["code"].(string)
	fc, err := app.Store.GetFileByCode(code)
	if err != nil || fc == nil {
		t.Fatalf("load share: %v", err)
	}
	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("outside-secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	createSymlinkOrSkip(t, relativeTarget(t, target, outside), target)
	if dl, err := app.buildLocalRefDownload(fc); err == nil {
		_ = dl.File.Close()
		t.Fatal("download followed a share path replaced by an outside symlink")
	}
	// The replacement link itself is also refused by admin operations.
	if _, err := app.ShareLocalFile("docs/mutable.txt", 1, "day"); err == nil {
		t.Fatal("new share followed outside symlink")
	}
	if _, err := app.DeleteLocalFile("docs/mutable.txt"); err == nil {
		t.Fatal("delete followed outside symlink")
	}
	if _, err := os.Stat(outside); err != nil {
		t.Fatalf("outside target was touched: %v", err)
	}
}

func TestLocalShareRejectsLexicalTraversal(t *testing.T) {
	app := newTaskTestApp(t)
	for _, rel := range []string{"../outside.txt", "docs/../../outside.txt"} {
		if _, err := app.ShareLocalFile(rel, 1, "day"); err == nil {
			t.Fatalf("ShareLocalFile accepted traversal %q", rel)
		}
		if _, err := app.DeleteLocalFile(rel); err == nil {
			t.Fatalf("DeleteLocalFile accepted traversal %q", rel)
		}
	}
	if _, err := app.ListLocalFiles("../"); err == nil {
		t.Fatal("ListLocalFiles accepted traversal parent path")
	}
}

func TestLocalShareConcurrentSymlinkSwapCannotEscapeRoot(t *testing.T) {
	app := newTaskTestApp(t)
	root := app.LocalRoot()
	inside := filepath.Join(root, "inside")
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.MkdirAll(inside, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	const sentinel = "OUTSIDE-SENTINEL-CONTENT"
	const safe = "inside-safe-content"
	if err := os.WriteFile(filepath.Join(inside, "safe.txt"), []byte(safe), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "safe.txt"), []byte(sentinel), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "victim.txt"), []byte(sentinel), 0o644); err != nil {
		t.Fatal(err)
	}
	outsideLinkTarget := relativeTarget(t, filepath.Join(root, "swap"), outside)
	swapLink := filepath.Join(root, "swap")
	createSymlinkOrSkip(t, "inside", swapLink)
	share, err := app.ShareLocalFile("swap/safe.txt", 1, "day")
	if err != nil {
		t.Fatalf("initial share: %v", err)
	}
	fc, err := app.Store.GetFileByCode(share["code"].(string))
	if err != nil || fc == nil {
		t.Fatalf("load share: %v", err)
	}

	stop := make(chan struct{})
	swapErr := make(chan error, 1)
	var finished = make(chan struct{})
	go func() {
		defer close(finished)
		targets := []string{"inside", outsideLinkTarget}
		tmp := filepath.Join(root, ".swap-next")
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			_ = os.Remove(tmp)
			if err := os.Symlink(targets[i%2], tmp); err != nil {
				select {
				case swapErr <- err:
				default:
				}
				return
			}
			if err := os.Rename(tmp, swapLink); err != nil {
				select {
				case swapErr <- err:
				default:
				}
				return
			}
			runtime.Gosched()
		}
	}()

	for i := 0; i < 400; i++ {
		dl, err := app.buildLocalRefDownload(fc)
		if err != nil {
			continue
		}
		data, rerr := io.ReadAll(dl.File)
		_ = dl.File.Close()
		if rerr != nil {
			t.Fatalf("read local download: %v", rerr)
		}
		if !bytes.Equal(data, []byte(safe)) {
			close(stop)
			<-finished
			t.Fatalf("download escaped root and returned %q", data)
		}
		_ = os.WriteFile(filepath.Join(inside, "victim.txt"), []byte("inside-victim"), 0o644)
		_, _ = app.DeleteLocalFile("swap/victim.txt")
		data, err = os.ReadFile(filepath.Join(outside, "victim.txt"))
		if err != nil || string(data) != sentinel {
			close(stop)
			<-finished
			t.Fatalf("delete touched outside victim: data=%q err=%v", data, err)
		}
	}
	close(stop)
	<-finished
	select {
	case err := <-swapErr:
		t.Fatalf("symlink swapper failed: %v", err)
	default:
	}
}
