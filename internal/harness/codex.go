package harness

import (
	"github.com/fcanela/kwak/internal/render"
	"github.com/fcanela/kwak/internal/wire"
)

// Codex is the Codex CLI. Its hooks run under `$SHELL -c`, so the harness is the hook's
// grandparent (spec 5.7). Its session ids are UUIDv7. kwak does not resume Codex sessions in the
// background yet (DV-14).
var Codex = &Harness{
	Name:  wire.HarnessCodex,
	Title: "Codex",
	// CODEX_SQLITE_HOME defaults to CODEX_HOME (codex docs, environment variables).
	FolderEnv:     []string{"CODEX_HOME", "CODEX_SQLITE_HOME"},
	DefaultFolder: ".codex",
	ToolPrefix:    "mcp__kwak__",
	StartDepth: func(goos string) int {
		// Until manual check M8 shows the hook process tree under PowerShell.
		if goos == "windows" {
			return 3
		}
		return 2
	},
	MetaSession:      true,
	Budget:           render.BudgetCodex,
	StopSpeaksAsUser: true,
	Output:           codexOutput,
	Reopen:           func(id string) string { return "codex resume " + id },
}

// codexOutput is Claude Code's shape, except at stop: Codex continues the turn only on a block
// decision, and gives its reason to the model as a user-role prompt (codex §0.3).
func codexOutput(event, _, text string) []byte {
	if event == wire.EventStop {
		return encode(blockOutput{"block", text})
	}
	name, ok := hookEventNames[event]
	if !ok {
		return nil
	}
	return encode(contextOutput{specific{name, text}})
}
