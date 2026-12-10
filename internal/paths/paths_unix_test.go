//go:build !windows

package paths

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func currentGOOS() string { return runtime.GOOS }

func TestOwnedDir(t *testing.T) {
	dir := t.TempDir()
	uid := os.Getuid()
	if !ownedDir(dir, uid) {
		t.Fatal("own temp dir not owned")
	}
	if ownedDir(dir, uid+1) {
		t.Fatal("owned by another uid")
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	if ownedDir(link, uid) {
		t.Fatal("symlink accepted")
	}
	f := filepath.Join(dir, "file")
	if err := os.WriteFile(f, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if ownedDir(f, uid) || ownedDir(filepath.Join(dir, "missing"), uid) {
		t.Fatal("file or missing path accepted")
	}
}

// UserDir takes a folder of this user that others cannot write, also through a link and also
// when its group may write (umask 002).
func TestUserDir(t *testing.T) {
	dir := t.TempDir()
	uid := os.Getuid()
	group := filepath.Join(dir, "group")
	world := filepath.Join(dir, "world")
	file := filepath.Join(dir, "file")
	link := filepath.Join(dir, "link")
	for p, mode := range map[string]os.FileMode{group: 0o775, world: 0o777} {
		if err := os.Mkdir(p, mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p, mode); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(group, link); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		path string
		uid  int
		want bool
	}{
		{dir, uid, true},
		{group, uid, true},
		{link, uid, true},
		{world, uid, false},
		{dir, uid + 1, false},
		{file, uid, false},
		{filepath.Join(dir, "missing"), uid, false},
		{"rel/dir", uid, false},
		{dir + "/../" + filepath.Base(dir), uid, false},
	} {
		if got := userDir(c.path, c.uid); got != c.want {
			t.Errorf("userDir(%q, %d) = %v, want %v", c.path, c.uid, got, c.want)
		}
	}
	if !UserDir(dir) {
		t.Error("UserDir of an own temp dir")
	}
}
