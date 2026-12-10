package setup

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"

	"github.com/fcanela/kwak/internal/paths"
	"github.com/fcanela/kwak/internal/wire"
)

func piEnv(t *testing.T) env {
	t.Helper()
	return env{piDir: filepath.Join(t.TempDir(), "pi"), piSet: true, exe: exe, goos: "linux"}
}

// foreignExit is the exit code of a mode that meets a file or server it must leave alone: --write
// fails, because kwak cannot do its job (JD2 A-003); --remove has nothing to do and succeeds.
func foreignExit(mode string) int {
	if mode == "--write" {
		return 1
	}
	return 0
}

func piPaths(e env) (ext, mcp string) {
	return filepath.Join(e.piDir, "extensions", "kwak.ts"), filepath.Join(e.piDir, "mcp.json")
}

func TestPiPrint(t *testing.T) {
	e := piEnv(t)
	code, out, errOut := runSetup(t, e, "pi")
	if code != 0 || errOut != "" {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	for _, s := range []string{e.piDir, "kwak setup pi --write", `"command": "` + exe + `"`, `"--harness",`, "PI_CODING_AGENT_DIR"} {
		if !strings.Contains(out, s) {
			t.Errorf("steps lack %q:\n%s", s, out)
		}
	}
	if exists(e.piDir) {
		t.Fatal("printing the steps wrote the Pi dir")
	}
	var b bytes.Buffer
	if err := Print(&b, wire.HarnessPi); err != nil || !strings.Contains(b.String(), "kwak setup pi --write") {
		t.Fatalf("Print pi: %v\n%s", err, b.String())
	}
}

func TestPiWriteFresh(t *testing.T) {
	e := piEnv(t)
	ext, mcp := piPaths(e)
	code, out, errOut := runSetup(t, e, "pi", "--write")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	if got := read(t, ext); got != piExtension(exe) || !strings.Contains(got, `const KWAK_EXE = "`+exe+`";`) {
		t.Fatalf("extension:\n%s", got)
	}
	want := specJSON(t, `{"mcpServers":{"kwak":{"command":"`+exe+`","args":["mcp","--harness","pi"],"exposure":"direct","description":"kwak: talk to other agents"}}}`)
	if got := parseJSON(t, mcp); !jsonEqual(got, want) {
		t.Fatalf("mcp.json: %v", got)
	}
	if !strings.Contains(out, ext) || !strings.Contains(out, mcp) {
		t.Fatalf("output does not name the files:\n%s", out)
	}
	_, out, _ = runSetup(t, e, "pi", "--write")
	if !strings.Contains(out, "already") || strings.Contains(out, "Added") || strings.Contains(out, "Updated") {
		t.Fatalf("second write:\n%s", out)
	}
	if read(t, ext) != piExtension(exe) {
		t.Fatal("second write changed the extension")
	}
}

func jsonEqual(a, b any) bool { return sameJSON(marshal(a), marshal(b)) }

func TestPiMergeAndRemoveKeepOthers(t *testing.T) {
	e := piEnv(t)
	ext, mcp := piPaths(e)
	other := `{"theme":"x","mcpServers":{"a":{"command":"node","args":["a.js"]},"z":{"url":"https://x.test/mcp"}}}`
	write(t, mcp, other)
	if code, _, errOut := runSetup(t, e, "pi", "--write"); code != 0 {
		t.Fatalf("write: %s", errOut)
	}
	got := parseJSON(t, mcp).(map[string]any)
	servers := got["mcpServers"].(map[string]any)
	if got["theme"] != "x" || len(servers) != 3 || servers["kwak"] == nil || !jsonEqual(servers["a"], specJSON(t, `{"command":"node","args":["a.js"]}`)) {
		t.Fatalf("merge lost something: %v", got)
	}
	if code, out, errOut := runSetup(t, e, "pi", "--remove"); code != 0 || !strings.Contains(out, mcp) {
		t.Fatalf("remove: exit %d %s %s", code, out, errOut)
	}
	if !jsonEqual(parseJSON(t, mcp), specJSON(t, other)) {
		t.Fatalf("remove did not restore mcp.json: %s", read(t, mcp))
	}
	if exists(ext) {
		t.Fatal("remove left the extension")
	}
}

func TestPiRemoveDeletesFilesKwakMade(t *testing.T) {
	e := piEnv(t)
	ext, mcp := piPaths(e)
	runSetup(t, e, "pi", "--write")
	if code, _, errOut := runSetup(t, e, "pi", "--remove"); code != 0 {
		t.Fatal(errOut)
	}
	if exists(ext) || exists(mcp) {
		t.Fatal("remove left files kwak made")
	}
	code, out, _ := runSetup(t, e, "pi", "--remove")
	if code != 0 || !strings.Contains(out, "no kwak") {
		t.Fatalf("second remove: exit %d\n%s", code, out)
	}
}

func TestPiForeign(t *testing.T) {
	e := piEnv(t)
	ext, mcp := piPaths(e)
	foreign := `{"mcpServers":{"kwak":{"command":"/usr/bin/other","args":["x"]}}}`
	write(t, mcp, foreign)
	write(t, ext, "// my own extension\n")
	for _, mode := range []string{"--write", "--remove"} {
		code, out, errOut := runSetup(t, e, "pi", mode)
		if code != foreignExit(mode) || !strings.Contains(out, "left it alone") && !strings.Contains(out, "did not write") {
			t.Fatalf("%s: exit %d\n%s%s", mode, code, out, errOut)
		}
		if read(t, mcp) != foreign || read(t, ext) != "// my own extension\n" {
			t.Fatalf("%s changed a foreign file", mode)
		}
	}
}

func TestPiWriteChanged(t *testing.T) {
	e := piEnv(t)
	ext, mcp := piPaths(e)
	runSetup(t, e, "pi", "--write")
	write(t, mcp, strings.Replace(read(t, mcp), `"exposure": "direct"`, `"exposure": "direct", "env": {"A": "1"}, "lazy": true`, 1))
	e.exe = "/nix/store/new/bin/kwak"
	code, out, errOut := runSetup(t, e, "pi", "--write")
	if code != 0 || strings.Count(out, "Updated") != 2 {
		t.Fatalf("exit %d\n%s%s", code, out, errOut)
	}
	if read(t, ext) != piExtension(e.exe) {
		t.Fatal("extension not updated")
	}
	srv := parseJSON(t, mcp).(map[string]any)["mcpServers"].(map[string]any)["kwak"].(map[string]any)
	if srv["command"] != e.exe || srv["lazy"] != true || srv["env"] == nil {
		t.Fatalf("entry: %v", srv)
	}
}

func TestPiBadMCPWritesNothing(t *testing.T) {
	e := piEnv(t)
	ext, mcp := piPaths(e)
	for _, bad := range []string{"{not json", `{"mcpServers":[1]}`, `[]`} {
		write(t, mcp, bad)
		code, _, errOut := runSetup(t, e, "pi", "--write")
		if code != 1 || !strings.Contains(errOut, mcp) {
			t.Fatalf("%q: exit %d: %s", bad, code, errOut)
		}
		if exists(ext) || read(t, mcp) != bad {
			t.Fatalf("%q: something was written", bad)
		}
	}
}

func TestPiDevBuild(t *testing.T) {
	e := piEnv(t)
	e.dev, e.piSet = true, false
	for _, mode := range []string{"--write", "--remove"} {
		code, _, errOut := runSetup(t, e, "pi", mode)
		if code != 1 || !strings.Contains(errOut, "PI_CODING_AGENT_DIR you set") {
			t.Fatalf("%s: exit %d: %s", mode, code, errOut)
		}
	}
	if exists(e.piDir) {
		t.Fatal("the default Pi dir was touched")
	}
	if code, out, _ := runSetup(t, e, "pi"); code != 0 || !strings.Contains(out, "mcpServers") {
		t.Fatalf("print: exit %d", code)
	}
	e.piSet = true
	if code, _, errOut := runSetup(t, e, "pi", "--write"); code != 0 || !exists(filepath.Join(e.piDir, "mcp.json")) {
		t.Fatalf("explicit dir: exit %d: %s", code, errOut)
	}
}

func TestPiDevBuildRefusesExplicitDefaultDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	e := piEnv(t)
	e.dev = true
	e.piDir = filepath.Join(home, ".pi", "..", ".pi", "agent")
	for _, mode := range []string{"--write", "--remove"} {
		code, _, errOut := runSetup(t, e, "pi", mode)
		if code != 1 || !strings.Contains(errOut, "PI_CODING_AGENT_DIR you set") {
			t.Fatalf("%s: exit %d: %s", mode, code, errOut)
		}
	}
	if exists(filepath.Join(home, ".pi")) {
		t.Fatal("the default Pi dir was touched")
	}
}

func TestPiRemoveLeavesExtensionReplacedAfterInspection(t *testing.T) {
	e := piEnv(t)
	ext, mcp := piPaths(e)
	runSetup(t, e, "pi", "--write")
	const mine = "// my own extension\n"
	piBeforeMCPWrite = func() { write(t, ext, mine) }
	code, _, errOut := runSetup(t, e, "pi", "--remove")
	piBeforeMCPWrite = func() {}
	if code != 1 || read(t, ext) != mine || !strings.Contains(errOut, "was updated") || !strings.Contains(errOut, "left it alone") {
		t.Fatalf("exit %d: %s; extension %q", code, errOut, read(t, ext))
	}
	if exists(mcp) && strings.Contains(read(t, mcp), "kwak") {
		t.Errorf("mcp.json still has kwak: %s", read(t, mcp))
	}
}

func TestPiFlags(t *testing.T) {
	e := piEnv(t)
	ext, _ := piPaths(e)
	const profile = "/home/u/.nix-profile/bin/kwak"
	if code, _, errOut := runSetup(t, e, "pi", "--write", "--exe", profile); code != 0 || !strings.Contains(read(t, ext), `"`+profile+`"`) {
		t.Fatalf("--exe: exit %d: %s", code, errOut)
	}
	for _, args := range [][]string{{"pi", "--write", "--remove"}, {"pi", "--exe", "bin/kwak", "--write"}, {"pi", "extra"}} {
		if code, _, _ := runSetup(t, e, args...); code != 2 {
			t.Errorf("%v: exit %d, want 2", args, code)
		}
	}
}

func TestMainUsesPiDir(t *testing.T) {
	dir := t.TempDir()
	pi := filepath.Join(dir, "pi-home")
	t.Setenv(EnvPiDir, pi)
	t.Setenv(paths.EnvConfigDir, filepath.Join(dir, "kwakcfg"))
	t.Setenv("HOME", filepath.Join(dir, "home"))
	t.Setenv("USERPROFILE", filepath.Join(dir, "home"))
	var out, errOut bytes.Buffer
	if code := Main([]string{"pi", "--write", "--exe", exe}, nil, &out, &errOut); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	if !exists(filepath.Join(pi, "extensions", "kwak.ts")) || !exists(filepath.Join(pi, "mcp.json")) {
		t.Fatal("Main did not write into PI_CODING_AGENT_DIR")
	}
	if exists(filepath.Join(dir, "home", ".pi")) {
		t.Fatal("wrote to ~/.pi")
	}
	t.Setenv(EnvPiDir, "")
	out.Reset()
	if code := Main([]string{"pi"}, nil, &out, &errOut); code != 0 || !strings.Contains(out.String(), filepath.Join(dir, "home", ".pi", "agent")) {
		t.Fatalf("default dir: exit %d\n%s", code, out.String())
	}
}

// TestPiIntegrationFiles keeps integrations/pi equal to what kwak setup pi renders.
func TestPiIntegrationFiles(t *testing.T) {
	root := repoRoot(t)
	files := map[string]string{
		"kwak.ts":  strings.ReplaceAll(piExtension("/home/YOU/go/bin/kwak"), "YOU", "<you>"),
		"mcp.json": strings.ReplaceAll(string(piMCPDoc("/home/YOU/go/bin/kwak")), "YOU", "<you>"),
	}
	for name, want := range files {
		if got := read(t, filepath.Join(root, "integrations", "pi", name)); got != want {
			t.Errorf("integrations/pi/%s differs from the rendered file:\n%s\nwant:\n%s", name, got, want)
		}
	}
}

func TestPiExtensionHasOneExePlaceholder(t *testing.T) {
	if strings.Count(piExtension("/a/kwak"), "/a/kwak") != 1 || strings.Contains(piExtension("/a/kwak"), "<you>") {
		t.Fatal("the extension must name the exe once, and Render must replace the placeholder")
	}
	if got := piExtension(`C:\Users\u\kwak.exe`); !strings.Contains(got, `KWAK_EXE = "C:\\Users\\u\\kwak.exe";`) {
		t.Fatalf("a Windows path is not a TypeScript string:\n%s", got)
	}
}

func TestPiDevNamedBinaryRoundTrip(t *testing.T) {
	const devExe = "/home/u/kwak/bin/kwak-dev"
	f := newFixture(t)
	pi := filepath.Join(f.home, ".pi", "agent")
	e := env{piDir: pi, piSet: true, exe: devExe, goos: "linux"}
	ext, mcp := piPaths(e)
	if code, _, errOut := runSetup(t, e, "pi", "--write"); code != 0 {
		t.Fatal(errOut)
	}
	d := f.deps()
	d.Exe = devExe
	var out bytes.Buffer
	Doctor(d)(nil, nil, &out, &bytes.Buffer{})
	if !strings.Contains(out.String(), "ok    pi: ") {
		t.Fatalf("doctor:\n%s", out.String())
	}
	if code, _, errOut := runSetup(t, e, "pi", "--remove"); code != 0 || exists(ext) || exists(mcp) {
		t.Fatalf("remove: exit %d %s; ext %v mcp %v", code, errOut, exists(ext), exists(mcp))
	}
}

func TestPiRefusesUnsupportedBinaryName(t *testing.T) {
	e := piEnv(t)
	code, _, errOut := runSetup(t, e, "pi", "--write", "--exe", "/opt/bin/kwak-custom")
	if code != 1 || !strings.Contains(errOut, "kwak-custom") || exists(e.piDir) {
		t.Fatalf("exit %d: %s; dir exists %v", code, errOut, exists(e.piDir))
	}
}

func TestPiChangedMCPAbortsWriteAndRemove(t *testing.T) {
	for _, mode := range []string{"--write", "--remove"} {
		e := piEnv(t)
		ext, mcp := piPaths(e)
		if mode == "--remove" {
			runSetup(t, e, "pi", "--write")
		} else {
			write(t, mcp, `{"mcpServers":{}}`)
		}
		const edited = `{"mcpServers":{"mine":{"command":"x"}}}`
		// The seam fires right before the final check, so the extension work is done by then (write)
		// and the extension is still there (remove).
		var extAtSeam bool
		piBeforeMCPWrite = func() { extAtSeam = exists(ext); write(t, mcp, edited) }
		code, _, errOut := runSetup(t, e, "pi", mode)
		piBeforeMCPWrite = func() {}
		if code != 1 || !strings.Contains(errOut, "changed") || read(t, mcp) != edited {
			t.Errorf("%s: exit %d: %s; mcp.json %q", mode, code, errOut, read(t, mcp))
		}
		if !extAtSeam {
			t.Errorf("%s: the extension was not in place when mcp.json was checked", mode)
		}
		if mode == "--remove" && !exists(ext) {
			t.Errorf("--remove aborted on mcp.json but already removed the extension")
		}
	}
}

func TestPiUserKwakEntryWithOtherArgsIsForeign(t *testing.T) {
	const user = `{"mcpServers":{"kwak":{"command":"/opt/custom/kwak-dev","args":["--my","args"]}}}`
	e := piEnv(t)
	_, mcp := piPaths(e)
	write(t, mcp, user)
	for _, mode := range []string{"--write", "--remove"} {
		code, out, errOut := runSetup(t, e, "pi", mode)
		if code != foreignExit(mode) || !strings.Contains(out, "not kwak's") || read(t, mcp) != user {
			t.Errorf("%s: exit %d: %s%s; mcp.json %q", mode, code, out, errOut, read(t, mcp))
		}
	}
	f := newFixture(t)
	pi := filepath.Join(f.home, ".pi", "agent")
	write(t, filepath.Join(pi, "mcp.json"), user)
	write(t, filepath.Join(pi, "extensions", "kwak.ts"), piExtension(exe))
	f.env[EnvPiDir] = pi
	var out bytes.Buffer
	Doctor(f.deps())(nil, nil, &out, &bytes.Buffer{})
	if !strings.Contains(out.String(), "warn  pi: ") || !strings.Contains(out.String(), "is not kwak's") {
		t.Fatalf("doctor:\n%s", out.String())
	}
}

func TestPiDevBuildRefusesSymlinkedDefaultWithMissingLeaf(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if err := os.Mkdir(filepath.Join(home, ".pi"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(home, ".pi"), filepath.Join(home, "pi-alias")); err != nil {
		t.Skip("no symlinks:", err)
	}
	e := piEnv(t)
	e.dev = true
	e.piDir = filepath.Join(home, "pi-alias", "agent")
	for _, mode := range []string{"--write", "--remove"} {
		code, _, errOut := runSetup(t, e, "pi", mode)
		if code != 1 || !strings.Contains(errOut, "PI_CODING_AGENT_DIR you set") {
			t.Fatalf("%s: exit %d: %s", mode, code, errOut)
		}
	}
	if exists(filepath.Join(home, ".pi", "agent")) {
		t.Fatal("the default Pi dir was created")
	}
}

func TestPiRemoveExtensionReplacedWithoutMCPEntryClaimsNoUpdate(t *testing.T) {
	e := piEnv(t)
	ext, mcp := piPaths(e)
	runSetup(t, e, "pi", "--write")
	write(t, mcp, "{\"mcpServers\":{}}\n")
	const mine = "// my own extension\n"
	piBeforeMCPWrite = func() { write(t, ext, mine) }
	code, _, errOut := runSetup(t, e, "pi", "--remove")
	piBeforeMCPWrite = func() {}
	if code != 1 || read(t, ext) != mine || !strings.Contains(errOut, "left it alone") || strings.Contains(errOut, "was updated") {
		t.Fatalf("exit %d: %s; extension %q", code, errOut, read(t, ext))
	}
}

func defaultPi(t *testing.T) (home, def string) {
	t.Helper()
	home = t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	def = filepath.Join(home, ".pi", "agent")
	write(t, filepath.Join(def, "extensions", "kwak.ts"), piExtension(exe))
	write(t, filepath.Join(def, "mcp.json"), string(piMCPDoc(exe)))
	return
}

func devRefusedKeeping(t *testing.T, e env, def string) {
	t.Helper()
	for _, mode := range []string{"--write", "--remove"} {
		if code, _, errOut := runSetup(t, e, "pi", mode); code != 1 || !strings.Contains(errOut, "PI_CODING_AGENT_DIR you set") {
			t.Fatalf("%s: exit %d: %s", mode, code, errOut)
		}
	}
	if read(t, filepath.Join(def, "extensions", "kwak.ts")) != piExtension(exe) || read(t, filepath.Join(def, "mcp.json")) != string(piMCPDoc(exe)) {
		t.Fatal("the default environment changed")
	}
}

func TestPiDevBuildResolvesPaths(t *testing.T) {
	home, def := defaultPi(t)
	t.Chdir(home)
	e := piEnv(t)
	e.dev, e.piDir = true, filepath.Join(".pi", "agent")
	devRefusedKeeping(t, e, def)
	for _, part := range []string{"extensions", "mcp.json", "extensions/kwak.ts"} {
		e = piEnv(t)
		e.dev = true
		link := filepath.Join(e.piDir, part)
		if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(def, part), link); err != nil {
			t.Skip("no symlinks:", err)
		}
		devRefusedKeeping(t, e, def)
	}
	e = piEnv(t)
	e.dev = true
	if code, _, errOut := runSetup(t, e, "pi", "--write"); code != 0 {
		t.Fatalf("unrelated dir: exit %d: %s", code, errOut)
	}
}

// A dev mcp.json linked to a file with another name inside the real agent dir is the real
// environment too (A-010); unrelated dev dirs still work.
func TestPiDevBuildRefusesDifferentlyNamedTargetInsideDefaultDir(t *testing.T) {
	_, def := defaultPi(t)
	servers := filepath.Join(def, "servers.json")
	write(t, servers, `{"mcpServers":{}}`)
	e := piEnv(t)
	e.dev = true
	if err := os.MkdirAll(e.piDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(servers, filepath.Join(e.piDir, "mcp.json")); err != nil {
		t.Skip("no symlinks:", err)
	}
	devRefusedKeeping(t, e, def)
	if read(t, servers) != `{"mcpServers":{}}` {
		t.Fatal("the target in the default dir changed")
	}
	e2 := piEnv(t)
	e2.dev = true
	if code, _, errOut := runSetup(t, e2, "pi", "--write"); code != 0 {
		t.Fatalf("unrelated dir: exit %d: %s", code, errOut)
	}
}

func TestPiBinaryNameCaseOnUnix(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows names ignore case")
	}
	if runtime.GOOS != "windows" && isKwakBinary(`/opt/bin/team\kwak`) {
		t.Error(`team\kwak is one file name on Unix, not kwak`)
	}
	if !isKwakBinary("/b/kwak-dev.exe") || isKwakBinary("/b/KWAK") || isKwakBinary("/b/kwak.EXE") {
		t.Fatal("wrong ownership by case")
	}
	e := piEnv(t)
	_, mcp := piPaths(e)
	const wrapper = `{"mcpServers":{"kwak":{"command":"/x/KWAK","args":["mcp","--harness","pi"]}}}`
	write(t, mcp, wrapper)
	for _, mode := range []string{"--write", "--remove"} {
		if code, out, _ := runSetup(t, e, "pi", mode); code != foreignExit(mode) || !strings.Contains(out, "not kwak's") || read(t, mcp) != wrapper {
			t.Fatalf("%s: %d: %s", mode, code, out)
		}
	}
}

func TestPiWriteNeverReplacesExtensionItDidNotInspect(t *testing.T) {
	const mine = "// my own extension\n"
	e := piEnv(t)
	ext, mcp := piPaths(e)
	piBeforeExtWrite = func() { write(t, ext, mine) }
	code, _, errOut := runSetup(t, e, "pi", "--write")
	if code != 1 || read(t, ext) != mine || !strings.Contains(errOut, "appeared") || exists(mcp) {
		t.Fatalf("absent: exit %d: %s; extension %q", code, errOut, read(t, ext))
	}
	e.exe = "/old/bin/kwak"
	write(t, ext, piExtension(e.exe))
	e.exe = exe
	edited := piMarker + "\n// edited by hand\n"
	piBeforeExtWrite = func() { write(t, ext, edited) }
	code, _, errOut = runSetup(t, e, "pi", "--write")
	piBeforeExtWrite = func() {}
	if code != 1 || read(t, ext) != edited || !strings.Contains(errOut, "changed while kwak was working") || exists(mcp) {
		t.Fatalf("changed: exit %d: %s; extension %q", code, errOut, read(t, ext))
	}
}

func TestCreateNewFallsBackWithoutHardLinks(t *testing.T) {
	old := linkFn
	t.Cleanup(func() { linkFn = old })
	linkFn = func(a, b string) error { return &os.LinkError{Op: "link", Old: a, New: b, Err: syscall.EPERM} }
	dir := t.TempDir()
	p := filepath.Join(dir, "kwak.ts")
	if err := createNew(p, []byte("new")); err != nil || read(t, p) != "new" {
		t.Fatalf("fallback install: %v", err)
	}
	if err := createNew(p, []byte("other")); !errors.Is(err, fs.ErrExist) || read(t, p) != "new" {
		t.Fatalf("existing file must be refused and kept: %v", err)
	}
	if m, _ := filepath.Glob(filepath.Join(dir, ".kwak.ts.kwak-*")); len(m) != 0 {
		t.Errorf("temp left: %v", m)
	}
}

func TestPiNearMatchHeaderIsForeign(t *testing.T) {
	e := piEnv(t)
	ext, _ := piPaths(e)
	near := piMarker + " Maintained by our team.\n// mine\n"
	write(t, ext, near)
	for _, mode := range []string{"--write", "--remove"} {
		if code, out, errOut := runSetup(t, e, "pi", mode); code != foreignExit(mode) || !strings.Contains(out, "is not kwak's") || read(t, ext) != near {
			t.Fatalf("%s: exit %d: %s%s; extension %q", mode, code, out, errOut, read(t, ext))
		}
	}
	if st, err := piExtensionState(ext, piExtension(exe)); err != nil || st != piForeign {
		t.Fatalf("state %v, %v", st, err)
	}
}

func TestPiDevRechecksAfterCreatingDirs(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	e := piEnv(t)
	e.dev = true
	def := filepath.Join(home, ".pi", "agent")
	// The default dir comes into being, as the selected dir, between the first check and the write.
	piBeforeMkdir = func() {
		os.MkdirAll(filepath.Dir(def), 0o700)
		os.Symlink(e.piDir, def)
	}
	t.Cleanup(func() { piBeforeMkdir = func() {} })
	code, _, errOut := runSetup(t, e, "pi", "--write")
	if code != 1 || !strings.Contains(errOut, "PI_CODING_AGENT_DIR you set") {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	if exists(filepath.Join(e.piDir, "kwak.ts")) || exists(filepath.Join(e.piDir, "extensions", "kwak.ts")) || exists(filepath.Join(e.piDir, "mcp.json")) {
		t.Fatal("an integration file was written")
	}
}

func TestPiDevRefusalKeepsDirsAnotherProcessCreated(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	e := piEnv(t)
	e.dev = true
	def := filepath.Join(home, ".pi", "agent")
	piBeforeMkdir = func() {
		os.MkdirAll(filepath.Join(e.piDir, "extensions"), 0o700)
		os.MkdirAll(filepath.Dir(def), 0o700)
		os.Symlink(e.piDir, def)
	}
	t.Cleanup(func() { piBeforeMkdir = func() {} })
	code, _, errOut := runSetup(t, e, "pi", "--write")
	if code != 1 || !strings.Contains(errOut, "PI_CODING_AGENT_DIR you set") {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	if !exists(filepath.Join(e.piDir, "extensions")) {
		t.Fatal("setup removed dirs it did not create")
	}
}

// --remove of an extension that is a symlink removes the link and leaves what it points at
// (JD-A-007).
func TestPiRemoveSymlinkedExtensionLeavesTarget(t *testing.T) {
	e := piEnv(t)
	ext, _ := piPaths(e)
	if err := os.MkdirAll(filepath.Dir(ext), 0o700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "managed-kwak.ts")
	write(t, target, piExtension(exe))
	if err := os.Symlink(target, ext); err != nil {
		t.Skipf("no symlinks here: %v", err)
	}
	code, out, errOut := runSetup(t, e, "pi", "--remove")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	if _, err := os.Lstat(ext); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the link is still there (%v)\n%s", err, out)
	}
	if got := read(t, target); got != piExtension(exe) {
		t.Fatalf("the target was changed: %q", got)
	}
}

// A dev build that cannot find the home dir cannot tell the default Pi dir from another one, so
// it refuses --write and --remove, and still prints the steps (JD-A-008).
func TestPiDevBuildUnknownHomeFailsClosed(t *testing.T) {
	t.Setenv("HOME", "")
	t.Setenv("USERPROFILE", "")
	e := piEnv(t)
	e.dev = true
	for _, mode := range []string{"--write", "--remove"} {
		code, _, errOut := runSetup(t, e, "pi", mode)
		if code != 1 || !strings.Contains(errOut, "PI_CODING_AGENT_DIR you set") {
			t.Fatalf("%s: exit %d: %s", mode, code, errOut)
		}
	}
	if exists(e.piDir) {
		t.Fatal("a dev build with no home wrote a Pi dir")
	}
	if code, out, _ := runSetup(t, e, "pi"); code != 0 || !strings.Contains(out, "mcpServers") {
		t.Fatalf("print: exit %d", code)
	}
}

// Pi, like getAgentDir, reads a leading ~ in PI_CODING_AGENT_DIR as the home dir (JD-B-003).
func TestPiDirExpandsTilde(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	for set, want := range map[string]string{
		"~":              home,
		"~/envs/pi":      filepath.Join(home, "envs", "pi"),
		"~/":             home,
		"~other/pi":      "~other/pi",
		"/abs/~/pi":      "/abs/~/pi",
		"relative/~/pi":  "relative/~/pi",
		"/home/u/.pi/ag": "/home/u/.pi/ag",
	} {
		got, explicit := piDirOf(set)
		if got != want || !explicit {
			t.Errorf("piDirOf(%q) = %q, %v; want %q", set, got, explicit, want)
		}
	}
	e := piEnv(t)
	e.piDir, _ = piDirOf("~/envs/pi")
	if code, _, errOut := runSetup(t, e, "pi", "--write"); code != 0 || !exists(filepath.Join(home, "envs", "pi", "mcp.json")) {
		t.Fatalf("exit %d: %s", code, errOut)
	}
}

// The ownership marker is a line of its own, so a change in the prose below it does not disown
// files kwak wrote. A file from an earlier build, whose first line is the old prose, is still
// kwak's (JD-B-004).
func TestPiOwnershipMarker(t *testing.T) {
	const marker = "// kwak-managed-pi-extension v1"
	if piMarker != marker || !strings.HasPrefix(piExtension(exe), marker+"\n") {
		t.Fatalf("marker %q; extension starts %.80q", piMarker, piExtension(exe))
	}
	legacy := "// kwak extension for Pi. `kwak setup pi --write` renders this file into <agent dir>/extensions/kwak.ts,\n// older body\n"
	for name, c := range map[string]struct {
		body  string
		owned bool
	}{
		"marker":        {marker + "\n// anything below\n", true},
		"legacy prose":  {legacy, true},
		"marker suffix": {marker + " x\n", false},
		"marker v2":     {"// kwak-managed-pi-extension v2\n", false},
		"marker later":  {"// mine\n" + marker + "\n", false},
		"empty":         {"", false},
	} {
		if got := piOwned([]byte(c.body)); got != c.owned {
			t.Errorf("%s: owned %v, want %v", name, got, c.owned)
		}
	}
	e := piEnv(t)
	ext, _ := piPaths(e)
	write(t, ext, legacy)
	if code, _, errOut := runSetup(t, e, "pi", "--write"); code != 0 || read(t, ext) != piExtension(exe) {
		t.Fatalf("--write over a legacy file: exit %d: %s\n%s", code, errOut, read(t, ext))
	}
	write(t, ext, legacy)
	if code, _, errOut := runSetup(t, e, "pi", "--remove"); code != 0 || exists(ext) {
		t.Fatalf("--remove of a legacy file: exit %d: %s", code, errOut)
	}
}
