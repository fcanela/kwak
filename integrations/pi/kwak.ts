// kwak-managed-pi-extension v1
// kwak's extension for Pi. `kwak setup pi --write` writes this file into <Pi folder>/extensions/kwak.ts
// with KWAK_EXE set to the path of the kwak that wrote it. Do not edit the copy: run
// `kwak setup pi --write` again after an upgrade. It needs no packages besides Pi's own.
//
// It runs `kwak hook pi <event>` with no shell and with Pi's own environment, so the hook's parent
// is Pi and the hook sees Pi's folder variables. It writes the hook JSON on stdin and reads
// {"hookSpecificOutput":{"additionalContext":"..."}} from stdout. Any failure, or a kwak that is
// slow or missing, means "no text": it never throws and never holds Pi longer than the timeout.
//
// Where the text goes: Pi gives the model whatever an extension adds at session start, at a prompt
// and at the end of a turn as a user message, so kwak answers those three with a fixed notice only.
// Text from other agents comes with post-tool and is appended to the tool result. A tool that
// another tool called (event.parentToolCallId is set) has no result in the transcript, so the hook
// is not run for it.
import { spawn } from "node:child_process";
import type { ExtensionAPI, ExtensionContext } from "@earendil-works/pi-coding-agent";

const KWAK_EXE = "/home/<you>/go/bin/kwak";

// kwak's own timeouts are shorter; these only stop a stuck process.
const TIMEOUT_MS: Record<string, number> = { "session-start": 10000, "session-end": 2000 };

// kwak's answer is a few thousand characters; more than this is not kwak's answer.
const MAX_OUTPUT = 1 << 20;

// runHook returns the additionalContext kwak printed, or "".
function runHook(event: string, input: Record<string, unknown>): Promise<string> {
  return new Promise((resolve) => {
    let payload: string;
    try {
      payload = JSON.stringify(input);
    } catch {
      return resolve(""); // a tool input JSON cannot hold: no hook is started
    }
    const chunks: Buffer[] = [];
    let size = 0;
    let settled = false;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const finish = (ok: boolean) => {
      if (settled) return;
      settled = true;
      clearTimeout(timer);
      try {
        const text = ok ? JSON.parse(Buffer.concat(chunks).toString("utf8"))?.hookSpecificOutput?.additionalContext : "";
        resolve(typeof text === "string" ? text : "");
      } catch {
        resolve("");
      }
    };
    try {
      const child = spawn(KWAK_EXE, ["hook", "pi", event], { stdio: ["pipe", "pipe", "ignore"], windowsHide: true });
      // drop gives up on the child: it is killed, and its pipes and the process no longer keep
      // Pi alive, also when it ignores the signal or left a process holding the pipe.
      const drop = () => {
        child.kill("SIGKILL");
        child.stdout?.destroy();
        child.stdin?.destroy();
        child.unref();
        finish(false);
      };
      timer = setTimeout(drop, TIMEOUT_MS[event] ?? 4000);
      child.on("error", () => finish(false));
      child.on("close", (code) => finish(code === 0));
      child.stdout?.on("data", (d: Buffer) => {
        size += d.length;
        if (size > MAX_OUTPUT) drop();
        else chunks.push(d);
      });
      child.stdin?.on("error", () => {});
      child.stdin?.end(payload);
    } catch {
      finish(false);
    }
  });
}

export default function (pi: ExtensionAPI) {
  let startNotice = ""; // kwak's answer to session-start, given at the first prompt when the prompt hook has none
  let continued = false; // the turn was already continued since the last user prompt

  const call = (event: string, name: string, ctx: ExtensionContext, extra: Record<string, unknown> = {}) =>
    runHook(event, { session_id: ctx.sessionManager.getSessionId(), cwd: ctx.cwd, hook_event_name: name, ...extra }).catch(() => "");

  // event.reason is "startup" also for `pi --session <id>`, so a session that already has messages
  // is a resume. "new" is a fresh session, like Claude Code's /clear.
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
    // Both are fixed notices, and the prompt's one counts everything that still waits, so it
    // covers the one of the session start.
    const content = (await call("prompt", "UserPromptSubmit", ctx)) || startNotice;
    startNotice = "";
    if (content) return { message: { customType: "kwak", content, display: false } };
  });

  pi.on("tool_result", async (event, ctx) => {
    if (event.parentToolCallId) return;
    const text = await call("post-tool", "PostToolUse", ctx, { tool_name: event.toolName, tool_input: event.input });
    if (text) return { content: [...event.content, { type: "text" as const, text }] };
  });

  // The fixed notice continues the turn once, so the model can call a tool and get the messages.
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
