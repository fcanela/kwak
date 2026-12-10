package setup

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// kwak setup pi --write is the owner's approval of a Pi environment for unattended runs (JD-A-003):
// it records the dir in config.json's pi_agent_dirs, keeps every other key, and --remove drops it.
func TestPiWriteApprovesTheDir(t *testing.T) {
	e := piEnv(t)
	cfg := t.TempDir()
	e.configDir = func() (string, error) { return cfg, nil }
	path := filepath.Join(cfg, "config.json")
	otherPi := filepath.Join(t.TempDir(), "other", "pi")
	otherJSON, _ := json.Marshal(otherPi)
	if err := os.WriteFile(path, []byte(`{"version":1,"server":"https://x","pi_agent_dirs":[`+string(otherJSON)+`],"future_key":{"a":1}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	read := func() map[string]json.RawMessage {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]json.RawMessage
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	dirs := func() []string {
		var d []string
		json.Unmarshal(read()[piDirsKey], &d)
		return d
	}
	var out bytes.Buffer
	if err := approvePiDir(&out, e, true); err != nil {
		t.Fatal(err)
	}
	if want := []string{otherPi, e.piDir}; !slices.Equal(dirs(), want) {
		t.Fatalf("dirs %q, want %q", dirs(), want)
	}
	var fk bytes.Buffer
	json.Compact(&fk, read()["future_key"])
	if fk.String() != `{"a":1}` || !strings.Contains(out.String(), "Approved "+e.piDir) {
		t.Fatalf("other keys changed or no message: %s %s", fk.String(), out.String())
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", fi.Mode())
	}
	out.Reset()
	if err := approvePiDir(&out, e, true); err != nil || len(dirs()) != 2 || !strings.Contains(out.String(), "already approved") {
		t.Fatalf("second approval: %v %q %q", err, dirs(), out.String())
	}
	if err := approvePiDir(&out, e, false); err != nil || !slices.Equal(dirs(), []string{otherPi}) {
		t.Fatalf("remove: %v %q", err, dirs())
	}
	e2 := e
	e2.piDir = otherPi
	if err := approvePiDir(&out, e2, false); err != nil {
		t.Fatal(err)
	}
	if _, ok := read()[piDirsKey]; ok {
		t.Fatal("an empty list was kept")
	}
}

// A machine that is not paired has no config.json: setup says so and writes nothing.
func TestPiApproveUnpaired(t *testing.T) {
	e := piEnv(t)
	cfg := t.TempDir()
	e.configDir = func() (string, error) { return cfg, nil }
	var out bytes.Buffer
	if err := approvePiDir(&out, e, true); err != nil || !strings.Contains(out.String(), "not paired") {
		t.Fatalf("%v %q", err, out.String())
	}
	if _, err := os.Stat(filepath.Join(cfg, "config.json")); err == nil {
		t.Fatal("wrote a config.json")
	}
}

// Main wires --write and --remove to the approval.
func TestMainPiWriteAndRemoveApprove(t *testing.T) {
	dir := t.TempDir()
	pi := filepath.Join(dir, "pi-home")
	cfg := filepath.Join(dir, "kwakcfg")
	t.Setenv(EnvPiDir, pi)
	t.Setenv("KWAK_CONFIG_DIR", cfg)
	t.Setenv("HOME", filepath.Join(dir, "home"))
	if err := os.MkdirAll(cfg, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg, "config.json"), []byte(`{"version":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	if code := Main([]string{"pi", "--write", "--exe", exe}, nil, &out, &errOut); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	b, _ := os.ReadFile(filepath.Join(cfg, "config.json"))
	if !strings.Contains(string(b), pi) {
		t.Fatalf("not approved: %s", b)
	}
	if code := Main([]string{"pi", "--remove", "--exe", exe}, nil, &out, &errOut); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	b, _ = os.ReadFile(filepath.Join(cfg, "config.json"))
	if strings.Contains(string(b), pi) {
		t.Fatalf("still approved: %s", b)
	}
}

// Two writers whose read and write interleave must not lose an update or restore a withdrawal.
func TestPiApproveWritersAreSerialized(t *testing.T) {
	e := piEnv(t)
	cfg := t.TempDir()
	e.configDir = func() (string, error) { return cfg, nil }
	path := filepath.Join(cfg, "config.json")
	oldPi, newPi := filepath.Join(t.TempDir(), "old", "pi"), filepath.Join(t.TempDir(), "new", "pi")
	oldJSON, _ := json.Marshal(oldPi)
	if err := os.WriteFile(path, []byte(`{"version":1,"pi_agent_dirs":[`+string(oldJSON)+`]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	old := approveHook
	defer func() { approveHook = old }()
	approveHook = func() { time.Sleep(100 * time.Millisecond) }
	other := e
	other.piDir = newPi
	e.piDir = oldPi
	errs := make(chan error, 2)
	go func() { errs <- approvePiDir(io.Discard, e, false) }()
	go func() { errs <- approvePiDir(io.Discard, other, true) }()
	for range 2 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	b, _ := os.ReadFile(path)
	var m struct {
		Dirs []string `json:"pi_agent_dirs"`
	}
	json.Unmarshal(b, &m)
	if !slices.Equal(m.Dirs, []string{newPi}) {
		t.Fatalf("dirs %v", m.Dirs)
	}
}

func pairedEnv(t *testing.T, cfgJSON string) (env, string) {
	t.Helper()
	e := piEnv(t)
	cfg := t.TempDir()
	e.configDir = func() (string, error) { return cfg, nil }
	path := filepath.Join(cfg, "config.json")
	if err := os.WriteFile(path, []byte(cfgJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	return e, path
}

// A foreign extension or a foreign MCP server named kwak makes --write fail, names what the owner
// must free, and does not approve the dir (A-003): the allowlisted tool names could be someone else's.
func TestPiWriteForeignHalfFailsAndDoesNotApprove(t *testing.T) {
	const cfg = `{"version":1}`
	for _, c := range []struct{ name, extBody, mcpBody, want string }{
		{"extension", "// mine\n", "", "kwak.ts"},
		{"mcp", "", `{"mcpServers":{"kwak":{"command":"/usr/bin/other","args":["x"]}}}`, `MCP server named "kwak"`},
	} {
		t.Run(c.name, func(t *testing.T) {
			e, path := pairedEnv(t, cfg)
			ext, mcp := piPaths(e)
			if c.extBody != "" {
				write(t, ext, c.extBody)
			}
			if c.mcpBody != "" {
				write(t, mcp, c.mcpBody)
			}
			code, _, errOut := runSetup(t, e, "pi", "--write")
			if code != 1 || !strings.Contains(errOut, c.want) || !strings.Contains(errOut, "not approved") {
				t.Fatalf("exit %d: %s", code, errOut)
			}
			if read(t, path) != cfg {
				t.Fatalf("config.json changed: %s", read(t, path))
			}
		})
	}
}

// config.json holding null or a non-object is a clear error, and --write changes no Pi file (A-007).
func TestPiWriteRejectsBadConfigBeforeWriting(t *testing.T) {
	for _, bad := range []string{"null", "[1]", `"x"`} {
		for _, mode := range []string{"--write", "--remove"} {
			e, path := pairedEnv(t, bad)
			code, _, errOut := runSetup(t, e, "pi", mode)
			if code != 1 || !strings.Contains(errOut, path) {
				t.Fatalf("%q %s: exit %d: %s", bad, mode, code, errOut)
			}
			if exists(e.piDir) {
				t.Fatalf("%q %s: a Pi file was written", bad, mode)
			}
			if read(t, path) != bad {
				t.Fatalf("%q %s: config.json changed", bad, mode)
			}
		}
	}
}

// When pi_agent_dir also approves the dir, --remove says so and how to withdraw it (A-008).
func TestPiRemoveSaysWhenStillApprovedThroughPiAgentDir(t *testing.T) {
	e, path := pairedEnv(t, `{"version":1}`)
	dirJSON, _ := json.Marshal(e.piDir)
	write(t, path, `{"version":1,"pi_agent_dir":`+string(dirJSON)+`,"pi_agent_dirs":[`+string(dirJSON)+`]}`)
	code, out, errOut := runSetup(t, e, "pi", "--remove")
	if code != 0 || strings.Contains(out, "Withdrew the approval") ||
		!strings.Contains(out, "still approved") || !strings.Contains(out, "pi_agent_dir") || !strings.Contains(out, "kwak config pi-agent-dir off") {
		t.Fatalf("exit %d: %s%s", code, out, errOut)
	}
	if b := read(t, path); strings.Contains(b, "pi_agent_dirs") || !strings.Contains(b, `"pi_agent_dir"`) {
		t.Fatalf("config.json: %s", b)
	}
}
