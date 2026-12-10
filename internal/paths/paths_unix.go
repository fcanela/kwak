//go:build !windows

package paths

import (
	"os"
	"runtime"
	"strconv"
	"syscall"
)

func current() sys {
	s := baseSys(runtime.GOOS)
	uid := os.Getuid()
	s.uid = strconv.Itoa(uid)
	if runtime.GOOS == "linux" {
		d := "/run/user/" + s.uid
		if ownedDir(d, uid) {
			s.runUser = d
		}
	}
	return s
}

// ownedDir reports whether path is a directory, not a symlink, owned by uid.
func ownedDir(path string, uid int) bool {
	fi, err := os.Lstat(path)
	if err != nil || !fi.IsDir() {
		return false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == uid
}

// UserDir reports whether p is an absolute, clean path of an existing directory (links followed)
// that this user owns and that others cannot write. A group-writable one passes: with a private
// group per user (umask 002, the Ubuntu default) every folder a harness makes is group-writable.
func UserDir(p string) bool {
	return userDir(p, os.Getuid())
}

func userDir(p string, uid int) bool {
	if !cleanAbs(p) {
		return false
	}
	fi, err := os.Stat(p)
	if err != nil || !fi.IsDir() || fi.Mode().Perm()&0o002 != 0 {
		return false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == uid
}
