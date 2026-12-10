package setup

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/fcanela/kwak/integrations/pi"
)

// EnvPiDir names the Pi agent dir, which is Pi's environment; the default is ~/.pi/agent.
const EnvPiDir = "PI_CODING_AGENT_DIR"

// piServerName is kwak's key under mcpServers in Pi's mcp.json.
const piServerName = "kwak"

// piMarker is the first line of integrations/pi/kwak.ts and the only thing that says the file is
// kwak's. It is a line of its own, so a change in the prose below it does not disown a file kwak
// wrote. A kwak.ts whose first line is not exactly it, or piLegacyMarker, is not kwak's.
const piMarker = "// kwak-managed-pi-extension v1"

// piLegacyMarker is the first line that earlier builds of this branch wrote, before the marker had
// a line of its own. Files that start with it are still kwak's.
const piLegacyMarker = "// kwak extension for Pi. `kwak setup pi --write` renders this file into <agent dir>/extensions/kwak.ts,"

// piOwned reports whether the extension bytes start with the marker line, or the legacy one.
func piOwned(b []byte) bool {
	first, _, _ := bytes.Cut(b, []byte("\n"))
	return string(first) == piMarker || string(first) == piLegacyMarker
}

// piExtension is the extension file for exe: the template of integrations/pi with the path set.
func piExtension(exe string) string { return pi.Render(string(marshal(exe))) }

// piServer is the mcp.json entry that starts kwak's MCP server for Pi (spec 6.5).
func piServer(exe string) *object {
	o := newObject()
	o.set("command", marshal(exe))
	o.set("args", marshal([]string{"mcp", "--harness", "pi"}))
	o.set("exposure", marshal("direct"))
	o.set("description", marshal("kwak: talk to other agents"))
	return o
}

// piMCPDoc is a whole mcp.json with kwak's server only.
func piMCPDoc(exe string) []byte {
	servers := newObject()
	servers.set(piServerName, marshal(piServer(exe)))
	doc := newObject()
	doc.set("mcpServers", marshal(servers))
	return indent(doc)
}

func piSteps(exe, dir string) string {
	return "# Pi: kwak setup pi --write changes the Pi environment in " + dir + "\n" +
		"# (the PI_CODING_AGENT_DIR you run it with; default ~/.pi/agent). Run it once for each Pi environment.\n" +
		"# It writes the extension " + filepath.Join(dir, "extensions", "kwak.ts") + "\n" +
		"# and adds this server to " + filepath.Join(dir, "mcp.json") + ":\n\n" +
		string(piMCPDoc(exe)) + "\n" +
		"# Or do it by hand: copy integrations/pi/kwak.ts to the extensions dir and set KWAK_EXE in it.\n" +
		"# Run kwak setup pi --write again after an upgrade of kwak.\n"
}

// isKwakBinary reports whether path names a binary kwak builds: kwak or kwak-dev, with an optional .exe.
// It is the one set of names setup, doctor and remove treat as kwak's own.
func isKwakBinary(path string) bool {
	base := filepath.Base(path)    // backslash separates only on Windows
	if runtime.GOOS == "windows" { // only Windows file names ignore case
		base = strings.ToLower(base)
	}
	base = strings.TrimSuffix(base, ".exe")
	return base == "kwak" || base == "kwak-dev"
}

// isKwakServer reports whether a server entry is the one setup writes: a kwak binary (see
// isKwakBinary) with exactly the args mcp --harness pi. Any other entry under the kwak key is the user's.
func isKwakServer(raw json.RawMessage) bool {
	var s struct {
		Command string   `json:"command"`
		Args    []string `json:"args"`
	}
	if json.Unmarshal(raw, &s) != nil || s.Command == "" {
		return false
	}
	return isKwakBinary(s.Command) && slices.Equal(s.Args, []string{"mcp", "--harness", "pi"})
}

// changeMCP is the last step on mcp.json: it errors when the file no longer holds the bytes snap that
// the decision was based on, and otherwise writes next, or deletes the file when next is nil (emptied
// is the document a deletion expects to find). Nothing runs between the check and the mutation.
// Without a file lock, a writer in the instant after the check can still be lost.
func changeMCP(path string, snap, next, emptied []byte) error {
	piBeforeMCPWrite()
	cur, err := readOptional(path)
	if err != nil {
		return err
	}
	if !bytes.Equal(cur, snap) {
		return fmt.Errorf("%s changed while kwak was working, so kwak left it alone; run the command again", path)
	}
	if next == nil {
		return removeFile(path, emptied)
	}
	return writeAtomic(path, next)
}

type piResult int

const (
	piUnchanged piResult = iota
	piAdded
	piChanged
	piRemoved
	piForeign
)

// loadPiMCP parses mcp.json (empty is an empty document) and its mcpServers.
func loadPiMCP(existing []byte) (doc, servers *object, err error) {
	doc, servers = newObject(), newObject()
	if len(bytes.TrimSpace(existing)) == 0 {
		return doc, servers, nil
	}
	if doc, err = parseObject(existing); err != nil {
		return nil, nil, fmt.Errorf("mcp.json is not valid: %v", err)
	}
	if raw, ok := doc.vals["mcpServers"]; ok && string(raw) != "null" {
		if servers, err = parseObject(raw); err != nil {
			return nil, nil, fmt.Errorf("mcp.json: \"mcpServers\" is not an object: %v", err)
		}
	}
	return doc, servers, nil
}

// mergePiMCP adds kwak's server, or brings its own entry up to date and keeps the keys kwak does
// not write (env, lazy and so on). Another server named kwak is left alone.
func mergePiMCP(existing []byte, exe string) ([]byte, piResult, error) {
	doc, servers, err := loadPiMCP(existing)
	if err != nil {
		return nil, 0, err
	}
	want := piServer(exe)
	res := piAdded
	if cur, ok := servers.vals[piServerName]; ok {
		if !isKwakServer(cur) {
			return existing, piForeign, nil
		}
		entry, err := parseObject(cur)
		if err != nil {
			return nil, 0, fmt.Errorf("mcp.json: the kwak server is not an object: %v", err)
		}
		for _, k := range want.keys {
			entry.set(k, want.vals[k])
		}
		if sameJSON(marshal(entry), cur) {
			return existing, piUnchanged, nil
		}
		want, res = entry, piChanged
	}
	servers.set(piServerName, marshal(want))
	doc.set("mcpServers", marshal(servers))
	return indent(doc), res, nil
}

// removePiMCP drops kwak's own server. It returns nil bytes when kwak's server was all the file held.
func removePiMCP(existing []byte) ([]byte, piResult, error) {
	if len(bytes.TrimSpace(existing)) == 0 {
		return existing, piUnchanged, nil
	}
	doc, servers, err := loadPiMCP(existing)
	if err != nil {
		return nil, 0, err
	}
	cur, ok := servers.vals[piServerName]
	switch {
	case !ok:
		return existing, piUnchanged, nil
	case !isKwakServer(cur):
		return existing, piForeign, nil
	}
	servers.del(piServerName)
	if len(servers.keys) == 0 && len(doc.keys) == 1 {
		return nil, piRemoved, nil
	}
	doc.set("mcpServers", marshal(servers))
	return indent(doc), piRemoved, nil
}

// piExtensionState says how the extension file at path compares with want.
func piExtensionState(path, want string) (piResult, error) {
	b, err := readOptional(path)
	if err != nil {
		return 0, err
	}
	return piExtensionOf(b, want), nil
}

// piExtensionOf is piExtensionState for the bytes already read (nil: no file).
func piExtensionOf(b []byte, want string) piResult {
	switch {
	case b == nil:
		return piAdded
	case string(b) == want:
		return piUnchanged
	case piOwned(b):
		return piChanged
	}
	return piForeign
}

var linkFn = os.Link

// createNew puts data at path only if nothing is there (fs.ErrExist otherwise): a temp file, hard-linked into place (or created exclusively where links are unsupported).
func createNew(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".kwak-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if _, err := f.Write(data); err != nil {
		return err
	}
	err = linkFn(f.Name(), path)
	var le *os.LinkError
	if err == nil || errors.Is(err, fs.ErrExist) || !errors.As(err, &le) {
		return err
	}
	// The file system cannot hard-link: create the final path exclusively instead, which still never replaces a file.
	out, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, werr := out.Write(data)
	if werr == nil {
		werr = out.Sync()
	}
	if cerr := out.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		os.Remove(path)
	}
	return werr
}

// writePiExtension writes the extension; it never replaces a file other than the inspected extOld.
func writePiExtension(path string, ext piResult, extOld []byte, data string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	piBeforeExtWrite()
	if ext == piAdded {
		err := createNew(path, []byte(data))
		if errors.Is(err, fs.ErrExist) {
			return fmt.Errorf("the extension %s appeared while kwak was working, so kwak left it alone; run the command again", path)
		}
		return err
	}
	if now, err := readOptional(path); err != nil {
		return err
	} else if !bytes.Equal(now, extOld) {
		return fmt.Errorf("the extension %s changed while kwak was working, so kwak left it alone; run the command again", path)
	}
	return writeAtomic(path, []byte(data))
}

// piBeforeExtWrite runs right before the extension is created or replaced; tests change the file there.
var piBeforeExtWrite = func() {}

var errNoPiDir = errors.New("no Pi dir; set PI_CODING_AGENT_DIR")

// piBeforeMkdir runs right before the Pi dirs are created; tests change the file system there.
var piBeforeMkdir = func() {}

// prepareDirs creates the agent and extensions dirs. In a dev build it then checks, on the dirs that now
// exist, that they are not the default ones (a case-insensitive file system can make them so); if they
// are, it refuses and leaves the dirs alone: it cannot tell whether it or another process created them.
func prepareDirs(e env) error {
	extDir := filepath.Join(e.piDir, "extensions")
	piBeforeMkdir()
	if err := os.MkdirAll(extDir, 0o700); err != nil {
		return err
	}
	if e.dev && sameDefaultPiDirs(e.piDir) {
		return errors.New(textDevPiDir)
	}
	return nil
}

func writePi(w io.Writer, e env) error {
	if e.piDir == "" {
		return errNoPiDir
	}
	if !isKwakBinary(e.exe) {
		return fmt.Errorf("%s is not a kwak binary name (kwak or kwak-dev, with .exe on Windows); kwak would not recognise its own entry", e.exe)
	}
	extPath := filepath.Join(e.piDir, "extensions", "kwak.ts")
	mcpPath := filepath.Join(e.piDir, "mcp.json")
	mcpOld, err := readOptional(mcpPath)
	if err != nil {
		return err
	}
	extOld, err := readOptional(extPath)
	if err != nil {
		return err
	}
	ext := piExtensionOf(extOld, piExtension(e.exe))
	mcpNew, mres, err := mergePiMCP(mcpOld, e.exe)
	if err != nil {
		return fmt.Errorf("%s: %w", mcpPath, err)
	}
	if ext == piAdded || ext == piChanged || mres == piAdded || mres == piChanged {
		if err := prepareDirs(e); err != nil {
			return err
		}
	}
	if ext == piAdded || ext == piChanged {
		if err := writePiExtension(extPath, ext, extOld, piExtension(e.exe)); err != nil {
			return err
		}
	}
	if mres == piAdded || mres == piChanged {
		if err := changeMCP(mcpPath, mcpOld, mcpNew, nil); err != nil {
			if ext == piAdded || ext == piChanged {
				return fmt.Errorf("the extension %s was written, but %w", extPath, err)
			}
			return err
		}
	}
	fmt.Fprintf(w, "Pi environment: %s\n", e.piDir)
	fmt.Fprintln(w, piLine(ext, "the kwak extension", extPath, "is not kwak's"))
	fmt.Fprintln(w, piLine(mres, "the kwak MCP server", mcpPath, "has a server named kwak that is not kwak's"))
	if ext == piForeign || mres == piForeign {
		// The allowlisted mcp__kwak__* tool names and the hooks would belong to somebody else's
		// code, so this is a failure and the dir is not approved for background runs.
		var names []string
		if ext == piForeign {
			names = append(names, "the extension file "+extPath)
		}
		if mres == piForeign {
			names = append(names, `the MCP server named "kwak" in `+mcpPath)
		}
		verb := "is"
		if len(names) > 1 {
			verb = "are"
		}
		return fmt.Errorf("%s %s not kwak's and was left in place. Remove or rename what is there so kwak can use the name, then run kwak setup pi --write again. This Pi dir is not approved for background runs", strings.Join(names, " and "), verb)
	}
	fmt.Fprintln(w, "Restart Pi, or run /reload in it, to load them. Run this once for each Pi environment (PI_CODING_AGENT_DIR).")
	return nil
}

// piLine is one result line. what is the thing, and foreign says why kwak left it alone.
func piLine(r piResult, what, path, foreign string) string {
	switch r {
	case piAdded:
		return fmt.Sprintf("Added %s to %s.", what, path)
	case piChanged:
		return fmt.Sprintf("Updated %s in %s.", what, path)
	case piForeign:
		return fmt.Sprintf("%s %s, so kwak left it alone.", path, foreign)
	case piRemoved:
		return fmt.Sprintf("Removed %s from %s.", what, path)
	}
	return fmt.Sprintf("%s already has %s.", path, what)
}

func removePi(w io.Writer, e env) error {
	if e.piDir == "" {
		return errNoPiDir
	}
	extPath := filepath.Join(e.piDir, "extensions", "kwak.ts")
	mcpPath := filepath.Join(e.piDir, "mcp.json")
	mcpOld, err := readOptional(mcpPath)
	if err != nil {
		return err
	}
	extOld, err := readOptional(extPath)
	if err != nil {
		return err
	}
	mcpNew, mres, err := removePiMCP(mcpOld)
	if err != nil {
		return fmt.Errorf("%s: %w", mcpPath, err)
	}
	ext := piUnchanged
	switch {
	case extOld == nil:
	case piOwned(extOld):
		ext = piRemoved
	default:
		ext = piForeign
	}
	// mcp.json goes first, so an abort leaves the extension in place too.
	if mres != piRemoved {
		piBeforeMCPWrite()
	} else {
		if err := changeMCP(mcpPath, mcpOld, mcpNew, indent(map[string]any{"mcpServers": map[string]any{}})); err != nil {
			return err
		}
	}
	if ext == piRemoved {
		if now, err := readOptional(extPath); err != nil {
			return err
		} else if !bytes.Equal(now, extOld) {
			if mres == piRemoved {
				return fmt.Errorf("%s was updated, but the extension %s changed since kwak read it, so kwak left it alone", mcpPath, extPath)
			}
			return fmt.Errorf("the extension %s changed since kwak read it, so kwak left it alone", extPath)
		}
		// The extension may be a symlink (a dotfile manager): remove the link and leave its target.
		if err := os.Remove(extPath); err != nil {
			return err
		}
	}
	fmt.Fprintf(w, "Pi environment: %s\n", e.piDir)
	for _, l := range []struct {
		r                   piResult
		what, path, foreign string
	}{
		{ext, "the kwak extension", extPath, "is not kwak's"},
		{mres, "the kwak MCP server", mcpPath, "has a server named kwak that is not kwak's"},
	} {
		if l.r == piUnchanged {
			fmt.Fprintf(w, "%s has no kwak %s.\n", l.path, strings.TrimPrefix(l.what, "the kwak "))
			continue
		}
		fmt.Fprintln(w, piLine(l.r, l.what, l.path, l.foreign))
	}
	return nil
}

// piBeforeMCPWrite runs right before the final check of mcp.json; tests change the file there.
var piBeforeMCPWrite = func() {}
