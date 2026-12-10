// A scripted model for manual checks M26 and M27. No network. FAKE_SCRIPT holds one step per model
// call: "tool" (call probe_tool), "tool:<name>" (call that tool), "error" (fail the call) or "text"
// (answer "done"); after the list every call answers "done". Each request is logged to $PROBE_LOG
// as one JSON line, with the names of the tools the model was given.
import { getCurrentTools } from "@earendil-works/pi-ai";
import { createAssistantMessageEventStream } from "@earendil-works/pi-ai/compat";
import type { ExtensionAPI } from "@earendil-works/pi-coding-agent";
import { appendFileSync } from "node:fs";

const usage = { input: 0, output: 0, cacheRead: 0, cacheWrite: 0, totalTokens: 0, cost: { input: 0, output: 0, cacheRead: 0, cacheWrite: 0, total: 0 } };
const text = (m: any) => (typeof m.content === "string" ? m.content : (m.content ?? []).map((c: any) => c.text ?? c.type + ":" + (c.name ?? "")).join("|"));
let calls = 0;

export default function (pi: ExtensionAPI) {
  pi.registerProvider("fake", {
    baseUrl: "http://127.0.0.1:1",
    apiKey: "none",
    api: "fake-api",
    models: [{ id: "scripted", name: "Scripted", reasoning: false, input: ["text"], cost: { input: 0, output: 0, cacheRead: 0, cacheWrite: 0 }, contextWindow: 100000, maxTokens: 4096 }],
    streamSimple(model, context) {
      const stream = createAssistantMessageEventStream();
      const step = (process.env.FAKE_SCRIPT || "tool,text").split(",")[calls++] ?? "text";
      const messages = (context.messages as any[]).filter((m) => m.role !== "system").map((m) => m.role + "=" + text(m).slice(0, 200));
      const tools = getCurrentTools(context.messages as any).map((t: any) => t.name).sort();
      if (process.env.PROBE_LOG) appendFileSync(process.env.PROBE_LOG, JSON.stringify({ src: "model", call: calls, tools, messages }) + "\n");
      if (calls > 8) throw new Error("fake provider: too many model calls");
      const base = { role: "assistant" as const, api: model.api, provider: model.provider, model: model.id, usage, timestamp: Date.now() };
      if (step === "error") throw new Error("fake provider: scripted error");
      if (step === "tool" || step.startsWith("tool:")) {
        const toolCall = { type: "toolCall", id: "call_" + calls, name: step.slice(5) || "probe_tool", arguments: {} };
        const message: any = { ...base, content: [toolCall], stopReason: "toolUse" };
        stream.push({ type: "start", partial: { ...message, content: [] } } as any);
        stream.push({ type: "toolcall_start", contentIndex: 0, partial: message } as any);
        stream.push({ type: "toolcall_end", contentIndex: 0, toolCall, partial: message } as any);
        stream.push({ type: "done", reason: "toolUse", message } as any);
      } else {
        const message: any = { ...base, content: [{ type: "text", text: "done" }], stopReason: "stop" };
        stream.push({ type: "start", partial: { ...message, content: [] } } as any);
        stream.push({ type: "text_start", contentIndex: 0, partial: message } as any);
        stream.push({ type: "text_delta", contentIndex: 0, delta: "done", partial: message } as any);
        stream.push({ type: "text_end", contentIndex: 0, content: "done", partial: message } as any);
        stream.push({ type: "done", reason: "stop", message } as any);
      }
      stream.end();
      return stream;
    },
  });
}
