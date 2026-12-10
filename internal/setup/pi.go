package setup

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/fcanela/kwak/integrations/pi"
	"github.com/fcanela/kwak/internal/harness"
)

const textPiForeign = "has an MCP server named kwak that kwak did not write, so kwak left it alone"

var piArgs = []string{"mcp", "--harness", "pi"}

// piExtension is the extension kwak writes for the kwak at exe.
func piExtension(exe string) string { return pi.Extension(string(marshal(exe))) }

// piServer is kwak's server for the kwak at exe. old is the entry to update, or nil: the keys
// kwak does not set stay as they are.
func piServer(exe string, old json.RawMessage) json.RawMessage {
	s, err := parseObject(old)
	if err != nil {
		s = newObject()
	}
	s.set("command", marshal(exe))
	s.set("args", marshal(piArgs))
	// direct: Pi names the tools mcp__kwak__<tool>, the prefix of harness.Pi.
	s.set("exposure", marshal("direct"))
	return marshal(s)
}

// piMCPDoc is a whole mcp.json with kwak's server only.
func piMCPDoc(exe string) []byte {
	out, _, _ := mergePiMCP(nil, exe)
	return out
}

// isKwakPiServer reports whether an mcp.json server is one kwak wrote, at any path. It reads the
// keys "command" and "args" exactly: encoding/json would also take "Command" for a struct field.
func isKwakPiServer(raw json.RawMessage) bool {
	entry, err := parseObject(raw)
	if err != nil {
		return false
	}
	var command string
	var args []string
	if json.Unmarshal(entry.vals["command"], &command) != nil || json.Unmarshal(entry.vals["args"], &args) != nil ||
		!slices.Equal(args, piArgs) {
		return false
	}
	name := strings.ToLower(command[strings.LastIndexAny(command, `/\`)+1:])
	return name == "kwak" || name == "kwak.exe"
}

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

// mergePiMCP sets kwak's server in an mcp.json and leaves every other key alone.
func mergePiMCP(existing []byte, exe string) ([]byte, configResult, error) {
	doc, servers, err := loadPiMCP(existing)
	if err != nil {
		return nil, 0, err
	}
	want, res := piServer(exe, nil), configAdded
	if cur, ok := servers.vals["kwak"]; ok {
		if !isKwakPiServer(cur) {
			return existing, configForeign, nil
		}
		if want = piServer(exe, cur); sameJSON(cur, want) {
			return existing, configUnchanged, nil
		}
		res = configChanged
	}
	servers.set("kwak", want)
	doc.set("mcpServers", marshal(servers))
	return indent(doc), res, nil
}

// removePiMCP drops kwak's server. It returns nil when the file then holds nothing.
func removePiMCP(existing []byte) ([]byte, configResult, error) {
	doc, servers, err := loadPiMCP(existing)
	if err != nil {
		return nil, 0, err
	}
	cur, ok := servers.vals["kwak"]
	if !ok {
		return existing, configUnchanged, nil
	}
	if !isKwakPiServer(cur) {
		return existing, configForeign, nil
	}
	servers.del("kwak")
	if len(servers.keys) == 0 && len(doc.keys) == 1 {
		return nil, configRemoved, nil
	}
	doc.set("mcpServers", marshal(servers))
	return indent(doc), configRemoved, nil
}

// extensionState is what is at the extension's path.
type extensionState int

const (
	extensionMissing extensionState = iota // no file, or an empty one (what --remove leaves behind a link)
	extensionForeign                       // a file kwak did not write
	extensionCurrent                       // the extension this kwak writes
	extensionStale                         // an extension another kwak wrote
)

// piExtensionState compares the extension on disk with want, the one this kwak writes.
func piExtensionState(onDisk []byte, want string) extensionState {
	switch {
	case len(bytes.TrimSpace(onDisk)) == 0:
		return extensionMissing
	case !bytes.HasPrefix(onDisk, []byte(pi.Marker)):
		return extensionForeign
	case string(onDisk) == want:
		return extensionCurrent
	}
	return extensionStale
}

func piPaths(home string) (ext, mcp string) {
	return filepath.Join(home, "extensions", "kwak.ts"), filepath.Join(home, "mcp.json")
}

func piSteps(e env) (string, error) {
	if e.exeErr != nil {
		return "", e.exeErr
	}
	home := e.home
	if home == "" {
		// Bare `kwak setup` prints the steps without resolving a folder.
		home = "<Pi folder>"
	}
	ext, mcp := piPaths(home)
	return "# Pi: merge this into " + mcp + ":\n\n" + string(piMCPDoc(e.exe)) + "\n" +
		"# and put kwak's extension at " + ext + ".\n" +
		"# kwak writes both: kwak setup pi --write\n" +
		"# Pi's folder is --home, else PI_CODING_AGENT_DIR, else ~/.pi/agent.\n", nil
}

// piFiles are the two files of Pi's folder that kwak setup pi changes, as they are now. A nil
// content is a file that is not there.
type piFiles struct {
	extPath, mcpPath string
	ext, mcp         []byte
}

func readPiFiles(e env) (f piFiles, err error) {
	if e.home == "" {
		return f, errors.New("no Pi folder; set PI_CODING_AGENT_DIR or pass --home")
	}
	f.extPath, f.mcpPath = piPaths(e.home)
	if f.ext, err = readOptional(f.extPath); err != nil {
		return f, err
	}
	f.mcp, err = readOptional(f.mcpPath)
	return f, err
}

func writePi(w io.Writer, e env) error {
	f, err := readPiFiles(e)
	if err != nil {
		return err
	}
	extPath, mcpPath := f.extPath, f.mcpPath
	want := piExtension(e.exe)
	ext := piExtensionState(f.ext, want)
	if ext == extensionForeign {
		return fmt.Errorf("%s is an extension kwak did not write; move it away, then run kwak setup pi --write again", extPath)
	}
	mcpNew, mres, err := mergePiMCP(f.mcp, e.exe)
	if err != nil {
		return fmt.Errorf("%s: %w", mcpPath, err)
	}
	if err := os.MkdirAll(filepath.Dir(extPath), 0o700); err != nil {
		return err
	}
	if ext != extensionCurrent {
		if err := writeAtomic(extPath, []byte(want)); err != nil {
			return err
		}
	}
	if mres == configAdded || mres == configChanged {
		if err := writeAtomic(mcpPath, mcpNew); err != nil {
			return err
		}
	}
	switch ext {
	case extensionMissing:
		fmt.Fprintf(w, "Added kwak's extension at %s.\n", extPath)
	case extensionStale:
		fmt.Fprintf(w, "Updated kwak's extension at %s.\n", extPath)
	default:
		fmt.Fprintf(w, "%s is already kwak's extension.\n", extPath)
	}
	switch mres {
	case configAdded:
		fmt.Fprintf(w, "Added the kwak MCP server to %s.\n", mcpPath)
	case configChanged:
		fmt.Fprintf(w, "Updated the kwak MCP server in %s.\n", mcpPath)
	case configForeign:
		fmt.Fprintf(w, "%s %s.\n", mcpPath, textPiForeign)
	default:
		fmt.Fprintf(w, "%s already has the kwak MCP server.\n", mcpPath)
	}
	if ext != extensionCurrent || mres == configAdded || mres == configChanged {
		fmt.Fprintln(w, "Start Pi again to load them.")
	}
	return nil
}

func removePi(w io.Writer, e env) error {
	f, err := readPiFiles(e)
	if err != nil {
		return err
	}
	extPath, mcpPath := f.extPath, f.mcpPath
	mcpNew, mres, err := removePiMCP(f.mcp)
	if err != nil {
		return fmt.Errorf("%s: %w", mcpPath, err)
	}
	switch piExtensionState(f.ext, piExtension(e.exe)) {
	case extensionMissing:
		fmt.Fprintf(w, "%s is not there.\n", extPath)
	case extensionForeign:
		fmt.Fprintf(w, "%s is an extension kwak did not write, so it stays.\n", extPath)
	case extensionCurrent, extensionStale:
		if err := removeFile(extPath, nil); err != nil {
			return err
		}
		fmt.Fprintf(w, "Removed kwak's extension at %s.\n", extPath)
	}
	switch mres {
	case configRemoved:
		if mcpNew == nil {
			err = removeFile(mcpPath, []byte("{}\n"))
		} else {
			err = writeAtomic(mcpPath, mcpNew)
		}
		if err != nil {
			return err
		}
		fmt.Fprintf(w, "Removed the kwak MCP server from %s.\n", mcpPath)
	case configForeign:
		fmt.Fprintf(w, "%s %s.\n", mcpPath, textPiForeign)
	default:
		fmt.Fprintf(w, "%s has no kwak MCP server.\n", mcpPath)
	}
	return nil
}

// checkPi is kwak doctor for Pi: the extension and the MCP server of this kwak are in Pi's folder.
func (d *DoctorDeps) checkPi(r *report) {
	home := d.Getenv(harness.Pi.FolderEnv[0])
	if home == "" {
		home = filepath.Join(d.Home, filepath.FromSlash(harness.Pi.DefaultFolder))
	}
	if _, err := d.Stat(home); err != nil {
		r.line("skip", "pi", "no Pi folder at %s", home)
		return
	}
	extPath, mcpPath := piPaths(home)
	ext, _ := readOptional(extPath)
	mcp, _ := os.ReadFile(mcpPath)
	ok := true
	warn := func(format string, a ...any) {
		r.line("warn", "pi", format+"; run kwak setup pi --write", a...)
		ok = false
	}
	switch piExtensionState(ext, piExtension(d.Exe)) {
	case extensionMissing:
		warn("%s is missing", extPath)
	case extensionForeign:
		r.line("warn", "pi", "%s is an extension kwak did not write", extPath)
		ok = false
	case extensionStale:
		warn("%s differs from this kwak", extPath)
	}
	switch _, res, err := mergePiMCP(mcp, d.Exe); {
	case err != nil:
		r.line("warn", "pi", "%s: %v", mcpPath, err)
		ok = false
	case res == configAdded:
		warn("%s has no kwak MCP server", mcpPath)
	case res == configForeign:
		r.line("warn", "pi", "%s %s", mcpPath, textPiForeign)
		ok = false
	case res == configChanged:
		warn("the kwak MCP server in %s differs from this kwak", mcpPath)
	}
	if ok {
		r.line("ok", "pi", "extension and MCP server set")
	}
}
