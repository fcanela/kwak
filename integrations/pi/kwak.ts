// kwak-managed-pi-extension v1
// kwak extension for Pi. `kwak setup pi --write` renders this file into <agent dir>/extensions/kwak.ts,
// with KWAK_EXE set to the absolute path of the kwak that wrote it. Do not edit the copy: run
// `kwak setup pi --write` again after an upgrade. It needs no packages besides Pi's own.
//
// It runs `kwak hook pi <event>` (no shell, an argv array), writes the hook JSON on stdin and reads
// {"hookSpecificOutput":{"additionalContext":"..."}} from stdout. Any failure, or a kwak that is
// slow or missing, means "no text": it never throws and never holds Pi longer than the timeout.
//
// Where the text goes (spec 6.5): Pi gives user-role weight to everything an extension injects at
// session start, at a prompt and at the end of a turn, so those three carry only kwak's fixed
// notice. Text from other agents arrives in post-tool, appended to the tool result. A tool that
// another tool called (event.parentToolCallId is set: a codemode script, ctx.executeTool) never
// reaches the transcript, so the hook is not run for it and nothing is drained into a result nobody sees.
import { spawn } from "node:child_process";
import { resolve } from "node:path";
import { getAgentDir } from "@earendil-works/pi-coding-agent";
import type { ExtensionAPI, ExtensionContext } from "@earendil-works/pi-coding-agent";

const KWAK_EXE = "/home/<you>/go/bin/kwak";

// kwak's own timeouts are a little shorter (9 s, 3 s, 1 s); these only stop a stuck process.
const TIMEOUT_MS: Record<string, number> = { "session-start": 10000, "session-end": 2000 };

// The agent dir is sent absolute and clean: path.resolve drops a trailing separator, "." and ".."
// segments and doubled separators, which the listener would refuse (it accepts only a clean path).
const agentDir = () => resolve(getAgentDir());

// runHook returns the additionalContext kwak printed, or "".
function runHook(event: string, input: Record<string, unknown>): Promise<string> {
  return new Promise((resolve) => {
    const chunks: Buffer[] = [];
    let settled = false;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const finish = () => {
      if (settled) return;
      settled = true;
      clearTimeout(timer);
      try {
        const text = JSON.parse(Buffer.concat(chunks).toString("utf8"))?.hookSpecificOutput?.additionalContext;
        resolve(typeof text === "string" ? text : "");
      } catch {
        resolve("");
      }
    };
    try {
      const child = spawn(KWAK_EXE, ["hook", "pi", event], { stdio: ["pipe", "pipe", "ignore"], windowsHide: true });
      timer = setTimeout(() => {
        chunks.length = 0;
        child.kill();
        finish();
      }, TIMEOUT_MS[event] ?? 4000);
      child.on("error", () => {
        chunks.length = 0;
        finish();
      });
      child.on("close", finish);
      child.stdout?.on("data", (d: Buffer) => chunks.push(d));
      child.stdin?.on("error", () => {});
      child.stdin?.end(JSON.stringify(input));
    } catch {
      chunks.length = 0;
      finish();
    }
  });
}

export default function (pi: ExtensionAPI) {
  let startNotice = ""; // kwak's answer to session-start, shown with the first prompt
  let continued = false; // this extension already continued the turn since the last user prompt

  const call = (event: string, name: string, ctx: ExtensionContext, extra: Record<string, unknown> = {}) =>
    runHook(event, {
      session_id: ctx.sessionManager.getSessionId(),
      cwd: ctx.cwd,
      agent_dir: agentDir(),
      hook_event_name: name,
      ...extra,
    }).catch(() => "");

  // event.reason is "startup" even for `pi --session <id>`, so a session that already has
  // messages is a resume. "new" is a fresh session like Claude Code's /clear.
  const sourceOf = (reason: string, ctx: ExtensionContext) => {
    if (reason === "new") return "clear";
    if (reason === "fork") return "fork";
    if (reason === "reload" || reason === "resume") return "resume";
    return ctx.sessionManager.getEntries().some((e) => e.type === "message") ? "resume" : "startup";
  };

  pi.on("session_start", async (event, ctx) => {
    continued = false;
    startNotice = await call("session-start", "SessionStart", ctx, { source: sourceOf(event.reason, ctx) });
  });

  pi.on("before_agent_start", async (event, ctx) => {
    if (event.messageType !== "user") return;
    continued = false;
    const parts = [startNotice, await call("prompt", "UserPromptSubmit", ctx, { prompt: event.prompt })];
    startNotice = "";
    const content = parts.filter((p, i) => p && parts.indexOf(p) === i).join("\n\n");
    if (content) return { message: { customType: "kwak", content, display: false } };
  });

  pi.on("tool_result", async (event, ctx) => {
    if (event.parentToolCallId) return; // nested call: its result is not in the transcript
    const text = await call("post-tool", "PostToolUse", ctx, { tool_name: event.toolName, tool_input: event.input });
    if (text) return { content: [...event.content, { type: "text" as const, text }] };
  });

  pi.on("agent_before_settle", async (event, ctx) => {
    const text = await call("stop", "Stop", ctx, { stop_hook_active: continued });
    if (!text || continued) return;
    continued = true;
    return {
      entries: [...event.entries, { type: "custom_message" as const, customType: "kwak", content: text, display: false }],
      continue: true,
    };
  });

  pi.on("session_shutdown", async (_event, ctx) => {
    await call("session-end", "SessionEnd", ctx);
  });
}
