package paths

import (
	"os"
	"os/user"
)

func current() sys {
	s := baseSys("windows")
	s.localAppData = os.Getenv("LOCALAPPDATA")
	if u, err := user.Current(); err == nil {
		s.uid = u.Uid
	}
	return s
}

// UserDir reports whether p is an absolute, clean path of an existing directory (links followed).
// Windows has no owner or mode check here: the folder's ACL decides.
func UserDir(p string) bool {
	if !cleanAbs(p) {
		return false
	}
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}
