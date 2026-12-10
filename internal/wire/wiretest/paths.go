package wiretest

import (
	"path/filepath"
	"runtime"
)

// AbsDir is an absolute, clean directory path for the OS the test runs on: /a/b on Unix and
// C:\a\b on Windows, where a path with no drive is not absolute. Tests use it for values that
// wire.ValidAgentDir must accept.
func AbsDir(parts ...string) string {
	root := string(filepath.Separator)
	if runtime.GOOS == "windows" {
		root = `C:\`
	}
	return filepath.Join(append([]string{root}, parts...)...)
}
