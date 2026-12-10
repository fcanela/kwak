// Package pi holds kwak's extension for Pi. kwak.ts in this folder is the source; the binary
// embeds it, and `kwak setup pi --write` writes it with the path of kwak filled in.
package pi

import (
	_ "embed"
	"strings"
)

//go:embed kwak.ts
var extension string

// Marker starts every copy of the extension that kwak wrote.
const Marker = "// kwak-managed-pi-extension"

const exeLine = `const KWAK_EXE = "/home/<you>/go/bin/kwak";`

// Extension is the extension's source with KWAK_EXE set to exeLiteral, a JSON string.
func Extension(exeLiteral string) string {
	return strings.Replace(extension, exeLine, "const KWAK_EXE = "+exeLiteral+";", 1)
}
