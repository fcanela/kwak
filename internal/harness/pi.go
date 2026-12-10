package harness

import (
	"github.com/fcanela/kwak/internal/render"
	"github.com/fcanela/kwak/internal/wire"
)

// Pi is the Pi coding agent. kwak's extension (integrations/pi) runs `kwak hook pi <event>` with
// no shell, so the hook's parent is the harness (spec 5.7), and so is the MCP server's. Its
// session ids are UUIDv7. Its tool calls carry no session id and it gives its MCP servers no
// session variable, so the process tree finds the session. kwak does not run Pi in the background
// yet. Measured on Pi 1.9.0.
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
