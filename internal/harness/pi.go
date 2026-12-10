package harness

import (
	"github.com/fcanela/kwak/internal/render"
	"github.com/fcanela/kwak/internal/wire"
)

// Pi is the Pi coding agent. kwak's extension (integrations/pi) runs `kwak hook pi <event>` with
// no shell, so the hook's parent is the harness (spec 5.7), and so is the MCP server's. Its
// session ids are UUIDv7. Its tool calls carry no session id and it gives its MCP servers no
// session variable, so the process tree finds the session. Measured on Pi 1.9.0.
var Pi = &Harness{
	Name:  "pi",
	Title: "Pi",
	// PI_CODING_AGENT_SESSION_DIR defaults to a folder inside PI_CODING_AGENT_DIR.
	FolderEnv:     []string{"PI_CODING_AGENT_DIR", "PI_CODING_AGENT_SESSION_DIR"},
	DefaultFolder: ".pi/agent",
	ToolPrefix:    "mcp__kwak__",
	StartDepth:    func(string) int { return 1 },
	Budget:        render.BudgetCodex,
	// Whatever an extension adds at session start, at a prompt and at the end of a turn reaches
	// the model as a user message. Only a tool result does not (I8).
	UserVoice: []string{wire.EventSessionStart, wire.EventPrompt, wire.EventStop},
	Output:    piOutput,
	Reopen:    func(id string) string { return "pi --session " + id },
	Resume:    piResume,
	Responder: &Commands{First: piResponder, Continue: piResponder},
}

// piResponder is both commands of a responder run: --session-id opens the session with that id in
// the run's folder and creates it when there is none, so a follow-up also works after a first run
// that ended before Pi wrote the session, where --session finds nothing. The tools are Pi's
// read-only ones and kwak's reply, thread and inbox: no shell, no write, no send. No model is
// named: the run uses the default of the user's Pi folder, whatever its provider.
var piResponder = []string{"{exe}", "--session-id", "{session}", "--no-approve",
	"--tools", "read,grep,find,ls,mcp__kwak__reply,mcp__kwak__thread,mcp__kwak__inbox", "-p", "--", "{prompt}"}

// piResume reopens the session by id, which Pi does only from the session's folder: from another
// one it runs nothing. --session-id is not used, since it would start an empty session with the
// same id there. --no-approve keeps the run from loading the project's own .pi files (extensions,
// MCP servers, settings but for sessionDir, which Pi reads before trust), also in a project the
// user trusted. --tools leaves only kwak's tools:
// no built-in tool, no extension's tool, no other MCP server's. inbox is one of them because
// Pi's session start, prompt and end of turn carry only the notice (UserVoice): the run reads its
// messages in the result of inbox, or of any other tool. "--" ends the options, so a prompt that
// starts with "-" is still the prompt.
func piResume(exe, sessionID, prompt string) []string {
	return []string{exe, "--session", sessionID, "--no-approve",
		"--tools", "mcp__kwak__send,mcp__kwak__reply,mcp__kwak__thread,mcp__kwak__inbox", "-p", "--", prompt}
}

// piOutput is Claude Code's shape for every event: kwak's extension reads additionalContext and
// decides where the text goes.
func piOutput(event, _, text string) []byte {
	name, ok := hookEventNames[event]
	if !ok {
		return nil
	}
	return encode(contextOutput{specific{name, text}})
}
