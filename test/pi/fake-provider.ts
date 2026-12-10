// A scripted model for the Pi extension test (test/pi): no network and no real model. It calls
// the tools named in $PROBE_CALLS (comma separated, default probe_tool), one per request, then
// answers "done". It logs the pi process id and every request it gets (role and text of each
// message, and the names of the tools the request declares) to $PROBE_LOG, one JSON line each.
// outer_tool calls probe_tool as a nested call (ctx.executeTool).
import { getCurrentTools } from "@earendil-works/pi-ai";
import { createAssistantMessageEventStream } from "@earendil-works/pi-ai/compat";
import type { ExtensionAPI } from "@earendil-works/pi-coding-agent";
import { appendFileSync } from "node:fs";

const log = (o: object) => appendFileSync(process.env.PROBE_LOG!, JSON.stringify(o) + "\n");
const usage = { input: 0, output: 0, cacheRead: 0, cacheWrite: 0, totalTokens: 0, cost: { input: 0, output: 0, cacheRead: 0, cacheWrite: 0, total: 0 } };
const textOf = (m: any) =>
  typeof m.content === "string" ? m.content : (m.content ?? []).map((c: any) => c.text ?? "").join("");

export default function (pi: ExtensionAPI) {
  log({ ev: "load", pid: process.pid });
  pi.registerTool({
    name: "probe_tool",
    label: "Probe",
    description: "A tool that does nothing",
    parameters: { type: "object", properties: {}, additionalProperties: true } as any,
    async execute() {
      return { content: [{ type: "text", text: "probe ok" }], details: {} };
    },
  } as any);
  pi.registerTool({
    name: "outer_tool",
    label: "Outer",
    description: "A tool that calls probe_tool",
    parameters: { type: "object", properties: {}, additionalProperties: true } as any,
    async execute(_id: string, _params: unknown, _signal: unknown, _onUpdate: unknown, ctx: any) {
      const inner = await ctx.executeTool("probe_tool", { a: 2 });
      log({ ev: "nested", isError: inner?.isError ?? false });
      return { content: [{ type: "text", text: "outer ok" }], details: {} };
    },
  } as any);
  pi.registerProvider("fake", {
    baseUrl: "http://127.0.0.1:1",
    apiKey: "not-a-key",
    api: "fake-api",
    models: [
      {
        id: "scripted",
        name: "Scripted",
        reasoning: false,
        input: ["text"],
        cost: { input: 0, output: 0, cacheRead: 0, cacheWrite: 0 },
        contextWindow: 100000,
        maxTokens: 4096,
      },
    ],
    streamSimple(model, context) {
      const stream = createAssistantMessageEventStream();
      const msgs: any[] = context.messages as any[];
      log({
        ev: "request",
        messages: msgs.map((m) => ({ role: m.role, text: textOf(m) })),
        tools: (getCurrentTools(msgs as any) ?? []).map((t: any) => t.name),
      });
      const calls = (process.env.PROBE_CALLS || "probe_tool").split(",");
      const step = msgs.filter((m) => m.role === "toolResult").length;
      const base = { role: "assistant" as const, api: model.api, provider: model.provider, model: model.id, usage, timestamp: Date.now() };
      let message: any;
      if (step >= calls.length) {
        message = { ...base, content: [{ type: "text", text: "done" }], stopReason: "stop" };
        stream.push({ type: "start", partial: { ...message, content: [] } } as any);
        stream.push({ type: "text_start", contentIndex: 0, partial: message } as any);
        stream.push({ type: "text_delta", contentIndex: 0, delta: "done", partial: message } as any);
        stream.push({ type: "text_end", contentIndex: 0, content: "done", partial: message } as any);
        stream.push({ type: "done", reason: "stop", message } as any);
      } else {
        const toolCall = { type: "toolCall", id: "call_" + (step + 1), name: calls[step], arguments: { a: 1 } };
        message = { ...base, content: [toolCall], stopReason: "toolUse" };
        stream.push({ type: "start", partial: { ...message, content: [] } } as any);
        stream.push({ type: "toolcall_start", contentIndex: 0, partial: message } as any);
        stream.push({ type: "toolcall_end", contentIndex: 0, toolCall, partial: message } as any);
        stream.push({ type: "done", reason: "toolUse", message } as any);
      }
      stream.end();
      return stream;
    },
  });
}
