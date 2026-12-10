// Package pi holds the Pi extension that kwak setup pi writes (spec 6.5). The file is embedded so
// the binary and the file in the repo, which the Nix package ships, cannot differ.
package pi

import (
	_ "embed"
	"strings"
)

// Extension is integrations/pi/kwak.ts as it is in the repo, with Placeholder as the kwak path.
//
//go:embed kwak.ts
var Extension string

// Placeholder is the kwak path in Extension, as a TypeScript string literal.
const Placeholder = `"/home/<you>/go/bin/kwak"`

// Render is Extension with exeLiteral, a TypeScript string literal, as the kwak to run.
func Render(exeLiteral string) string {
	return strings.Replace(Extension, "KWAK_EXE = "+Placeholder, "KWAK_EXE = "+exeLiteral, 1)
}
