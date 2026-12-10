package setup

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fcanela/kwak/integrations/pi"
)

func piTestFiles(home string) (ext, mcp string) {
	return filepath.Join(home, "extensions", "kwak.ts"), filepath.Join(home, "mcp.json")
}

// kwak setup pi --write puts the extension and the MCP entry in Pi's folder and keeps what was
// there; --remove takes out only what kwak wrote.
func TestPiWriteAndRemove(t *testing.T) {
	home := filepath.Join(t.TempDir(), "agent")
	ext, mcp := piTestFiles(home)
	e := env{home: home, exe: exe, goos: "linux"}
	if code, _, errOut := runSetup(t, e, "pi", "--write"); code != 0 {
		t.Fatalf("write: exit %d: %s", code, errOut)
	}
	if got := read(t, ext); !strings.HasPrefix(got, pi.Marker) || !strings.Contains(got, `const KWAK_EXE = "`+exe+`";`) {
		t.Fatalf("extension:\n%.300s", got)
	}
	if got := read(t, mcp); got != string(piMCPDoc(exe)) {
		t.Fatalf("mcp.json:\n%s", got)
	}
	if code, out, _ := runSetup(t, e, "pi", "--write"); code != 0 || strings.Count(out, "already") != 2 {
		t.Fatalf("second write: exit %d: %s", code, out)
	}
	if code, _, _ := runSetup(t, e, "pi", "--remove"); code != 0 || exists(ext) || exists(mcp) {
		t.Fatalf("remove left a file kwak made: exit %d", code)
	}

	write(t, mcp, `{"theme":"dark","mcpServers":{"other":{"command":"node"}}}`)
	if code, _, errOut := runSetup(t, e, "pi", "--write"); code != 0 {
		t.Fatalf("merge: exit %d: %s", code, errOut)
	}
	if got := read(t, mcp); !strings.Contains(got, `"other"`) || !strings.Contains(got, `"theme"`) || !strings.Contains(got, `"kwak"`) {
		t.Fatalf("merged mcp.json:\n%s", got)
	}
	// An upgrade moves kwak: both files follow.
	moved := env{home: home, exe: "/opt/kwak/bin/kwak", goos: "linux"}
	if code, out, _ := runSetup(t, moved, "pi", "--write"); code != 0 || strings.Count(out, "Updated") != 2 ||
		!strings.Contains(read(t, ext), `"/opt/kwak/bin/kwak"`) || !strings.Contains(read(t, mcp), `"/opt/kwak/bin/kwak"`) {
		t.Fatalf("update: exit %d: %s", code, out)
	}
	if code, _, _ := runSetup(t, e, "pi", "--remove"); code != 0 || exists(ext) {
		t.Fatalf("remove: exit %d", code)
	}
	if got := read(t, mcp); !strings.Contains(got, `"other"`) || !strings.Contains(got, `"theme"`) || strings.Contains(got, `"kwak"`) {
		t.Fatalf("mcp.json after remove:\n%s", got)
	}
}

// An extension or an MCP server named kwak that kwak did not write is never changed.
func TestPiLeavesForeignFiles(t *testing.T) {
	home := filepath.Join(t.TempDir(), "agent")
	ext, mcp := piTestFiles(home)
	e := env{home: home, exe: exe, goos: "linux"}
	write(t, ext, "// mine\n")
	if code, _, errOut := runSetup(t, e, "pi", "--write"); code != 1 || !strings.Contains(errOut, "kwak did not write") {
		t.Fatalf("foreign extension: exit %d: %s", code, errOut)
	}
	if read(t, ext) != "// mine\n" || exists(mcp) {
		t.Fatal("a refused write changed a file")
	}
	if code, out, _ := runSetup(t, e, "pi", "--remove"); code != 0 || read(t, ext) != "// mine\n" || !strings.Contains(out, "kwak did not write") {
		t.Fatalf("remove of a foreign extension: exit %d: %s", code, out)
	}
	os.Remove(ext)
	const foreign = `{"mcpServers":{"kwak":{"command":"node","args":["x.mjs"]}}}`
	write(t, mcp, foreign)
	for _, mode := range []string{"--write", "--remove"} {
		if code, out, errOut := runSetup(t, e, "pi", mode); code != 0 || !strings.Contains(out, "left it alone") || read(t, mcp) != foreign {
			t.Fatalf("%s with a foreign server: exit %d: %s%s", mode, code, out, errOut)
		}
	}
	write(t, mcp, `[1,2]`)
	if code, _, errOut := runSetup(t, e, "pi", "--write"); code != 1 || strings.Count(errOut, "mcp.json") != 1 ||
		!strings.Contains(errOut, "mcp.json: not valid: ") || read(t, mcp) != `[1,2]` {
		t.Fatalf("bad mcp.json: exit %d: %s", code, errOut)
	}
}

// A dev build changes Pi's config only in a folder that was named (decision 40).
func TestPiDevBuild(t *testing.T) {
	home := filepath.Join(t.TempDir(), "agent")
	for _, mode := range []string{"--write", "--remove"} {
		code, _, errOut := runSetup(t, env{home: home, exe: exe, goos: "linux", dev: true}, "pi", mode)
		if code != 1 || !strings.Contains(errOut, "--home or PI_CODING_AGENT_DIR") || exists(home) {
			t.Fatalf("%s: exit %d: %s", mode, code, errOut)
		}
	}
	if code, _, errOut := runSetup(t, env{home: home, exe: exe, goos: "linux", dev: true, homeSet: true}, "pi", "--write"); code != 0 {
		t.Fatalf("named folder: exit %d: %s", code, errOut)
	}
}

// The folder is --home, else PI_CODING_AGENT_DIR, else ~/.pi/agent; the steps name it.
func TestPiHomeAndSteps(t *testing.T) {
	dir := t.TempDir()
	getenv := func(k string) string {
		if k == "PI_CODING_AGENT_DIR" {
			return filepath.Join(dir, "env")
		}
		return ""
	}
	none := func(string) string { return "" }
	cases := []struct {
		e    env
		args []string
		want string
	}{
		{env{getenv: getenv, userHome: dir}, []string{"pi", "--home", filepath.Join(dir, "flag")}, filepath.Join(dir, "flag")},
		{env{getenv: getenv, userHome: dir}, []string{"pi"}, filepath.Join(dir, "env")},
		{env{getenv: none, userHome: dir}, []string{"pi"}, filepath.Join(dir, ".pi", "agent")},
	}
	for _, c := range cases {
		c.e.exe, c.e.goos = exe, "linux"
		code, out, errOut := runSetup(t, c.e, c.args...)
		if code != 0 || !strings.Contains(out, filepath.Join(c.want, "mcp.json")) || !strings.Contains(out, `"--harness"`) ||
			!strings.Contains(out, "kwak setup pi --write") {
			t.Errorf("%v: exit %d: %s%s", c.args, code, out, errOut)
		}
	}
}

// integrations/pi holds the files kwak setup pi writes, for a placeholder path.
func TestPiIntegrationFiles(t *testing.T) {
	dir := filepath.Join(repoRoot(t), "integrations", "pi")
	const placeholder = "/home/<you>/go/bin/kwak"
	if got := read(t, filepath.Join(dir, "mcp.json")); got != string(piMCPDoc(placeholder)) {
		t.Errorf("integrations/pi/mcp.json differs from the rendered entry:\n%s", piMCPDoc(placeholder))
	}
	src := read(t, filepath.Join(dir, "kwak.ts"))
	if piExtension(placeholder) != src || !strings.HasPrefix(src, pi.Marker) {
		t.Error("integrations/pi/kwak.ts is not what kwak writes for the placeholder path")
	}
	if got := piExtension(`C:\Users\me\kwak.exe`); !strings.Contains(got, `const KWAK_EXE = "C:\\Users\\me\\kwak.exe";`) || got == src {
		t.Error("the path is not written as a string literal")
	}
}

func TestDoctorPi(t *testing.T) {
	dir := t.TempDir()
	home := filepath.Join(dir, ".pi", "agent")
	check := func() string {
		var out bytes.Buffer
		d := DoctorDeps{Getenv: func(string) string { return "" }, Home: dir, Exe: exe, GOOS: "linux"}
		d.fill()
		d.checkPi(&report{w: &out})
		return out.String()
	}
	if got := check(); !strings.HasPrefix(got, "skip  pi: no Pi folder at "+home) {
		t.Fatalf("no folder: %s", got)
	}
	os.MkdirAll(home, 0o700)
	if got := check(); strings.Count(got, "warn  pi:") != 2 || strings.Count(got, "kwak setup pi --write") != 2 {
		t.Fatalf("nothing installed: %s", got)
	}
	if code, _, errOut := runSetup(t, env{home: home, exe: "/old/kwak", goos: "linux"}, "pi", "--write"); code != 0 {
		t.Fatal(errOut)
	}
	if got := check(); strings.Count(got, "differs from this kwak") != 2 {
		t.Fatalf("another kwak's files: %s", got)
	}
	if code, _, errOut := runSetup(t, env{home: home, exe: exe, goos: "linux"}, "pi", "--write"); code != 0 {
		t.Fatal(errOut)
	}
	if got := check(); !strings.HasPrefix(got, "ok    pi:") || strings.Contains(got, "warn") {
		t.Fatalf("installed: %s", got)
	}
}

// An update of kwak's MCP server changes only its command, args and exposure: what the user
// added to the entry stays.
func TestPiUpdateKeepsTheUsersFields(t *testing.T) {
	home := filepath.Join(t.TempDir(), "agent")
	_, mcp := piTestFiles(home)
	write(t, mcp, `{"mcpServers":{"kwak":{"command":"/old/kwak","args":["mcp","--harness","pi"],"exposure":"lazy","enabled":false,"env":{"A":"<b>"}}}}`)
	e := env{home: home, exe: exe, goos: "linux"}
	if code, out, errOut := runSetup(t, e, "pi", "--write"); code != 0 || !strings.Contains(out, "Updated the kwak MCP server") {
		t.Fatalf("exit %d: %s%s", code, out, errOut)
	}
	got := read(t, mcp)
	for _, want := range []string{`"command": "` + exe + `"`, `"exposure": "direct"`, `"enabled": false`, `"A": "<b>"`} {
		if !strings.Contains(got, want) {
			t.Errorf("mcp.json lacks %s:\n%s", want, got)
		}
	}
	if code, out, _ := runSetup(t, e, "pi", "--write"); code != 0 || !strings.Contains(out, "already has the kwak MCP server") || read(t, mcp) != got {
		t.Fatalf("second write: exit %d: %s", code, out)
	}
}

// A dotfile manager keeps the extension behind a link: --remove empties the target and keeps the
// link, and the next --write fills it again.
func TestPiRemoveAndWriteThroughALink(t *testing.T) {
	dir := t.TempDir()
	home := filepath.Join(dir, "agent")
	ext, _ := piTestFiles(home)
	real := filepath.Join(dir, "dotfiles", "kwak.ts")
	write(t, real, "")
	os.MkdirAll(filepath.Dir(ext), 0o700)
	if err := os.Symlink(real, ext); err != nil {
		t.Skip("no symlinks here:", err)
	}
	e := env{home: home, exe: exe, goos: "linux"}
	for i := 0; i < 2; i++ {
		if code, _, errOut := runSetup(t, e, "pi", "--write"); code != 0 || !strings.HasPrefix(read(t, real), pi.Marker) {
			t.Fatalf("write %d: exit %d: %s", i, code, errOut)
		}
		if code, _, errOut := runSetup(t, e, "pi", "--remove"); code != 0 || read(t, real) != "" {
			t.Fatalf("remove %d: exit %d: %s", i, code, errOut)
		}
	}
}

// Bare `kwak setup` prints the steps with no folder resolved: they name Pi's folder, not a path
// relative to where kwak runs.
func TestPiStepsWithoutAFolder(t *testing.T) {
	text, err := piSteps(env{exe: exe, goos: "linux"})
	if err != nil || !strings.Contains(text, "<Pi folder>/mcp.json") || !strings.Contains(text, "<Pi folder>/extensions/kwak.ts") {
		t.Fatalf("%v\n%s", err, text)
	}
}

// Only the exact keys "command" and "args" say whose an MCP server is: a server of another program
// with keys that differ in case is not kwak's, and is neither changed nor removed.
func TestPiServerKeysAreExact(t *testing.T) {
	home := filepath.Join(t.TempDir(), "agent")
	_, mcp := piTestFiles(home)
	const foreign = `{"mcpServers":{"kwak":{"command":"node","args":["worker.js"],"Command":"kwak","Args":["mcp","--harness","pi"]}}}`
	write(t, mcp, foreign)
	e := env{home: home, exe: exe, goos: "linux"}
	for _, mode := range []string{"--write", "--remove"} {
		if code, out, errOut := runSetup(t, e, "pi", mode); code != 0 || !strings.Contains(out, "left it alone") || read(t, mcp) != foreign {
			t.Fatalf("%s: exit %d: %s%s\n%s", mode, code, out, errOut, read(t, mcp))
		}
	}
}

// An MCP server named kwak is kwak's only when both parts say so: a binary named kwak, and the
// args `mcp --harness pi`. An entry wrong in one part alone belongs to the user and is neither
// changed nor removed. The name of the binary is compared without case, for Windows.
func TestPiServerOwnership(t *testing.T) {
	foreign := map[string]string{
		"right args, another command": `{"mcpServers":{"kwak":{"command":"node","args":["mcp","--harness","pi"]}}}`,
		"right command, other args":   `{"mcpServers":{"kwak":{"command":"/usr/local/bin/kwak","args":["serve"]}}}`,
	}
	for name, doc := range foreign {
		home := filepath.Join(t.TempDir(), "agent")
		_, mcp := piTestFiles(home)
		write(t, mcp, doc)
		e := env{home: home, exe: exe, goos: "linux"}
		for _, mode := range []string{"--write", "--remove"} {
			if code, out, errOut := runSetup(t, e, "pi", mode); code != 0 || !strings.Contains(out, "left it alone") || read(t, mcp) != doc {
				t.Errorf("%s, %s: exit %d: %s%s\n%s", name, mode, code, out, errOut, read(t, mcp))
			}
		}
	}
	home := filepath.Join(t.TempDir(), "agent")
	_, mcp := piTestFiles(home)
	write(t, mcp, `{"mcpServers":{"kwak":{"command":"C:\\tools\\KWAK.EXE","args":["mcp","--harness","pi"]}}}`)
	e := env{home: home, exe: exe, goos: "linux"}
	if code, out, errOut := runSetup(t, e, "pi", "--write"); code != 0 || !strings.Contains(out, "Updated the kwak MCP server") ||
		!strings.Contains(read(t, mcp), `"command": "`+exe+`"`) {
		t.Errorf("KWAK.EXE: exit %d: %s%s\n%s", code, out, errOut, read(t, mcp))
	}
	if code, out, _ := runSetup(t, e, "pi", "--remove"); code != 0 || !strings.Contains(out, "Removed the kwak MCP server") {
		t.Errorf("remove of kwak's entry: exit %d: %s", code, out)
	}
}

// kwak doctor names what it found in Pi's folder that kwak did not write, and an mcp.json that is
// not a JSON object.
func TestDoctorPiProblems(t *testing.T) {
	cases := []struct {
		name     string
		ext, mcp string // "" keeps what kwak setup pi --write wrote
		want     string
	}{
		{"a foreign extension", "// mine\n", "", "kwak.ts is an extension kwak did not write"},
		{"a foreign server", "", `{"mcpServers":{"kwak":{"command":"node","args":["x.mjs"]}}}`, "has an MCP server named kwak that kwak did not write"},
		{"an invalid mcp.json", "", `[1,2]`, "mcp.json: not valid: "},
		{"mcpServers that is not an object", "", `{"mcpServers":[1]}`, `mcp.json: "mcpServers" is not an object: `},
	}
	for _, c := range cases {
		dir := t.TempDir()
		home := filepath.Join(dir, ".pi", "agent")
		if code, _, errOut := runSetup(t, env{home: home, exe: exe, goos: "linux"}, "pi", "--write"); code != 0 {
			t.Fatal(errOut)
		}
		ext, mcp := piTestFiles(home)
		if c.ext != "" {
			write(t, ext, c.ext)
		}
		if c.mcp != "" {
			write(t, mcp, c.mcp)
		}
		var out bytes.Buffer
		d := DoctorDeps{Getenv: func(string) string { return "" }, Home: dir, Exe: exe, GOOS: "linux"}
		d.fill()
		d.checkPi(&report{w: &out})
		got := out.String()
		// The file is named once, by its path.
		if strings.Count(got, "warn  pi:") != 1 || !strings.Contains(got, c.want) || strings.Contains(got, "ok    pi:") ||
			strings.Count(got, "mcp.json") > 1 {
			t.Errorf("%s:\n%s", c.name, got)
		}
	}
}
