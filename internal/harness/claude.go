package harness

import (
	"strings"

	"github.com/fcanela/kwak/internal/render"
	"github.com/fcanela/kwak/internal/wire"
)

// Claude is Claude Code. Its hooks are exec form, so the hook's parent is the harness (spec 5.7).
// Its session ids are UUIDv4.
var Claude = &Harness{
	Name:          wire.HarnessClaude,
	Title:         "Claude Code",
	FolderEnv:     []string{"CLAUDE_CONFIG_DIR"},
	DefaultFolder: ".claude",
	ToolPrefix:    "mcp__plugin_kwak_kwak__",
	StartDepth:    func(string) int { return 1 },
	EnvSession:    "CLAUDE_CODE_SESSION_ID",
	Budget:        render.BudgetClaude,
	Output:        claudeOutput,
	Reopen:        func(id string) string { return "claude --resume " + id },
	Resume: func(exe, id, prompt string) []string {
		return ClaudeResumeArgv(exe, id, prompt, ClaudeResumeStrictMCP)
	},
	Responder: &Commands{First: claudeResponder("--session-id"), Continue: claudeResponder("--resume")},
	Screen:    claudeScreen,
}

// claudeResponder is a responder run of Claude Code: a new question starts the session with the
// id kwak picked (--session-id), a follow-up resumes it (--resume). Like ClaudeResumeArgv: the
// prompt right after -p, a flag after each variadic list, only kwak's MCP server, and dontAsk, so
// only the listed tools run. The read tools are not limited to the folder (spec 5.18).
func claudeResponder(session string) []string {
	return []string{"{exe}", "-p", "{prompt}", session, "{session}", "--model", "sonnet",
		"--tools", "Read,Grep,Glob", "--allowedTools", "Read,Grep,Glob,mcp__kwak__reply,mcp__kwak__thread",
		"--strict-mcp-config", "--mcp-config", claudeResumeMCPConfig, "--permission-mode", "dontAsk"}
}

// claudeScreen asks haiku with no tools, no MCP server and no user settings, so no plugin or hook
// loads (spec 5.16).
func claudeScreen(exe string) string {
	return shQuote(exe) + ` -p "$prompt" --model haiku --setting-sources project --tools "" \
  --strict-mcp-config --mcp-config '{"mcpServers":{}}' --permission-mode dontAsk`
}

// shQuote quotes s for sh, inside single quotes (a quote in s is closed, escaped and reopened).
func shQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func claudeOutput(event, hookEvent, text string) []byte {
	name, ok := hookEventNames[event]
	if !ok {
		return nil
	}
	if event == wire.EventPostTool && hookEvent == "PostToolUseFailure" {
		name = hookEvent
	}
	return encode(contextOutput{specific{name, text}})
}

// ClaudeResumeStrictMCP picks a background run's tool fence (spec 5.11). true: only a kwak MCP
// server, whose tools are then named mcp__kwak__*. false is the fallback if a live run refuses
// those tools: the plugin's servers stay and dontAsk alone denies every tool not allowed.
const ClaudeResumeStrictMCP = true

// claudeResumeMCPConfig is the only MCP server of a strict run and of a responder run: the same
// command as the plugin's.
const claudeResumeMCPConfig = `{"mcpServers":{"kwak":{"command":"kwak","args":["mcp","--harness","claude"]}}}`

// ClaudeResumeArgv is the Claude Code argv of 5.11: the prompt right after -p, then only flags.
// Each variadic list (--tools, --allowedTools, --mcp-config) is followed by another flag.
func ClaudeResumeArgv(exe, sessionID, prompt string, strict bool) []string {
	argv := []string{exe, "-p", prompt, "--resume", sessionID, "--tools", ""}
	if strict {
		argv = append(argv, "--allowedTools", "mcp__kwak__send,mcp__kwak__reply,mcp__kwak__thread",
			"--strict-mcp-config", "--mcp-config", claudeResumeMCPConfig)
	} else {
		argv = append(argv, "--allowedTools", "mcp__plugin_kwak_kwak__send,mcp__plugin_kwak_kwak__reply,mcp__plugin_kwak_kwak__thread")
	}
	return append(argv, "--permission-mode", "dontAsk")
}
