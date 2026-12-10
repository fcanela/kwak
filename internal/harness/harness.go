// Package harness holds what kwak knows about each agent harness it runs in: how its hooks and
// MCP server sit in the process tree, how its hook output must look, how it names kwak's tools,
// whether a hook can speak with the user's voice, and how a session is resumed. The protocol
// with the registrar does not depend on any of it (wire.ValidHarness only checks the name's
// shape), so a new harness is a new Harness value in All and needs no server deploy.
package harness

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"

	"github.com/fcanela/kwak/internal/proc"
	"github.com/fcanela/kwak/internal/render"
	"github.com/fcanela/kwak/internal/wire"
)

// Harness describes one agent harness. A nil func field means the harness does not have that
// feature; the zero value of the other fields is the safe default.
type Harness struct {
	Name wire.Harness
	// Title is the harness's name for people, as kwak's texts show it.
	Title string
	// Binary is the command that starts the harness, looked up on PATH by kwak config
	// resume-exe; empty is Name.
	Binary string
	// FolderEnv names the environment variables that pick the harness's folders (settings,
	// credentials, plugins, sessions), the main one first. The harness defines them, not kwak.
	// kwak hook reports the ones set in the harness's environment, and a background run of the
	// session gets exactly those (spec 5.11): an unset one means the harness's default folder.
	// Folders only, never a secret: the values are kept in state.json.
	FolderEnv []string
	// DefaultFolder is the main folder when FolderEnv[0] is unset, relative to the home directory.
	DefaultFolder string
	// ToolPrefix is what the harness puts before kwak's MCP tool names.
	ToolPrefix string
	// StartDepth is how many of a hook's ancestors may be the harness process when a session
	// starts (spec 5.7): 1 when the harness runs hooks directly, 2 when it runs them in a shell.
	StartDepth func(goos string) int
	// EnvSession names the environment variable the harness gives its MCP servers with the
	// session id, or "" (spec 5.7, rule 3).
	EnvSession string
	// MetaSession: the harness's tool calls carry _meta.sessionId and _meta.threadId, which pick
	// the session and the helper of a call (spec 5.7, rule 1).
	MetaSession bool
	// Budget is the default number of characters per delivery (spec 5.5).
	Budget int
	// UserVoice lists the hook events whose output the harness gives the model as a user
	// message. At those kwak prints only a fixed notice, and other agents' text waits for the next
	// tool result, so it never speaks with the user's voice (I8, DV-4). Never the post-tool event:
	// the text has to arrive somewhere.
	UserVoice []string
	// Output is what `kwak hook` prints for the listener's text, or nil. hookEvent is the
	// harness's own event name from stdin, when it sends one. Text is never empty.
	Output func(event, hookEvent, text string) []byte
	// Reopen is the command a person runs to open the session again, for kwak inbox.
	Reopen func(sessionID string) string
	// Resume is the argv of a background run of a session (spec 5.11), or nil when kwak cannot
	// run the harness in the background.
	Resume func(exe, sessionID, prompt string) []string
	// AgentKey is the UUID the registrar names the session's agent from: the agent's name ends
	// with its last 16 hex digits. nil keeps the session id, which suits ids whose last 16 hex
	// digits are random (UUIDv4, UUIDv7).
	AgentKey func(sessionID string) string
	// Responder is kwak's default command for a responder run of this harness (spec 5.18), or nil
	// when there is none. The harness must take a session id kwak picks before the run (DV-21).
	Responder *Commands
	// Screen is the sh command of kwak's default screener (spec 5.16) for the harness at exe, or
	// nil when there is none. It reads the prompt from $prompt and the message from stdin, prints
	// the model's answer, and gives the model no tools, no MCP server and no plugin or hook.
	Screen func(exe string) string
}

// Commands are the argv templates of a responder run: First for a new question, Continue for a
// follow-up in its thread. Placeholders: {exe} (the harness's resume_exe), {prompt}, {session}
// and {dir}.
type Commands struct {
	First, Continue []string
}

// All lists every harness this kwak supports.
var All = []*Harness{Claude, Codex, Pi}

// Default is the harness kwak commands take when none is named: kwak config resume-exe, the
// responder (responder_harness) and the default screener.
var Default = Claude

// ResumeExeCommand is the kwak command that records the path of the harness for background runs.
func (h *Harness) ResumeExeCommand() string {
	if h == Default {
		return "kwak config resume-exe"
	}
	return "kwak config resume-exe --harness " + string(h.Name)
}

// Resumable names the harnesses whose sessions kwak runs in the background, for a sentence:
// "Claude Code and Pi".
func Resumable() string {
	var ts []string
	for _, h := range All {
		if h.Resume != nil {
			ts = append(ts, h.Title)
		}
	}
	if len(ts) < 2 {
		return strings.Join(ts, "")
	}
	return strings.Join(ts[:len(ts)-1], ", ") + " and " + ts[len(ts)-1]
}

// Lookup returns the harness named name.
func Lookup(name wire.Harness) (*Harness, bool) {
	for _, h := range All {
		if h.Name == name {
			return h, true
		}
	}
	return nil, false
}

// Get returns the harness named name, or one with no features for a name this kwak does not
// know, such as a session in a state file written by another build (Unknown).
func Get(name wire.Harness) *Harness {
	if h, ok := Lookup(name); ok {
		return h
	}
	return Unknown(name)
}

// Unknown is a harness named name with no features: it speaks with the user's voice at every
// event that prints, has no output and is never resumed.
func Unknown(name wire.Harness) *Harness {
	return &Harness{Name: name, StartDepth: func(string) int { return 2 }, Budget: render.BudgetCodex,
		UserVoice: []string{wire.EventSessionStart, wire.EventPrompt, wire.EventStop}}
}

// SpeaksAsUser reports whether the harness gives the output of hook event to the model as a
// user message (UserVoice).
func (h *Harness) SpeaksAsUser(event string) bool { return slices.Contains(h.UserVoice, event) }

// BinaryName is the command that starts the harness.
func (h *Harness) BinaryName() string {
	if h.Binary != "" {
		return h.Binary
	}
	return string(h.Name)
}

// Folders returns the harness's folder variables that getenv has set: what kwak hook reports.
func (h *Harness) Folders(getenv func(string) string) map[string]string {
	var out map[string]string
	for _, name := range h.FolderEnv {
		if v := getenv(name); v != "" {
			if out == nil {
				out = map[string]string{}
			}
			out[name] = v
		}
	}
	return out
}

// KeepFolders keeps the entries of env that name a folder variable of the harness with an
// absolute, clean path: what the listener stores for a session. The folder itself is checked when
// a run is planned.
func (h *Harness) KeepFolders(env map[string]string) map[string]string {
	var out map[string]string
	for _, name := range h.FolderEnv {
		v := env[name]
		if v == "" || !filepath.IsAbs(v) || filepath.Clean(v) != v {
			continue
		}
		if out == nil {
			out = map[string]string{}
		}
		out[name] = v
	}
	return out
}

// RunEnv is the environment change of a run of a session whose folders are folders: every folder
// variable of the harness, with "" for one to remove, so the run never takes the listener's own.
func (h *Harness) RunEnv(folders map[string]string) map[string]string {
	out := make(map[string]string, len(h.FolderEnv))
	for _, name := range h.FolderEnv {
		out[name] = folders[name]
	}
	return out
}

// Names lists the names of All, for usage lines.
func Names() []string {
	out := make([]string, len(All))
	for i, h := range All {
		out[i] = string(h.Name)
	}
	return out
}

// Tool returns the kwak tool behind a tool name of this harness, such as
// "mcp__plugin_kwak_kwak__helper" on Claude.
func (h *Harness) Tool(name string) (string, bool) {
	return wire.ToolFromName(h.ToolPrefix, name)
}

// Probe is the part of a hook's caller chain that may be the harness process (spec 5.7): at
// session start the first StartDepth ancestors, for other hooks at least {C[1], C[2]}.
func (h *Harness) Probe(chain []proc.ID, goos string, start bool) []proc.ID {
	n := h.StartDepth(goos)
	if !start {
		n = max(n, 2)
	}
	if len(chain) < 2 {
		return nil
	}
	return append([]proc.ID(nil), chain[1:min(len(chain), 1+n)]...)
}

// SessionKey is the id the registrar gets for a session of this harness.
func (h *Harness) SessionKey(sessionID string) string {
	if h.AgentKey == nil {
		return sessionID
	}
	return h.AgentKey(sessionID)
}

type specific struct {
	HookEventName     string `json:"hookEventName"`
	AdditionalContext string `json:"additionalContext"`
}

type contextOutput struct {
	HookSpecificOutput specific `json:"hookSpecificOutput"`
}

type blockOutput struct {
	Decision string `json:"decision"`
	Reason   string `json:"reason"`
}

// hookEventNames are the hook event names Claude Code and Codex share.
var hookEventNames = map[string]string{
	wire.EventSessionStart: "SessionStart",
	wire.EventPrompt:       "UserPromptSubmit",
	wire.EventPostTool:     "PostToolUse",
	wire.EventStop:         "Stop",
}

func encode(v any) []byte {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if enc.Encode(v) != nil {
		return nil
	}
	return b.Bytes()
}
