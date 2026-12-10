// A stand-in for `kwak mcp`, for manual check M27: an MCP server on stdio with the names of kwak's
// tools. Each answers "<tool> ok" and is logged to $PROBE_LOG.
import { appendFileSync } from "node:fs";
import { createInterface } from "node:readline";

const names = ["send", "reply", "thread", "inbox", "status", "helper"];
const send = (o) => process.stdout.write(JSON.stringify({ jsonrpc: "2.0", ...o }) + "\n");
createInterface({ input: process.stdin }).on("line", (line) => {
  let m;
  try {
    m = JSON.parse(line);
  } catch {
    return;
  }
  if (m.id === undefined) return;
  if (m.method === "initialize") {
    send({ id: m.id, result: { protocolVersion: m.params?.protocolVersion ?? "2024-11-05", capabilities: { tools: {} }, serverInfo: { name: "kwak-stand-in", version: "0" } } });
  } else if (m.method === "tools/list") {
    send({ id: m.id, result: { tools: names.map((name) => ({ name, description: name, inputSchema: { type: "object", properties: {} } })) } });
  } else if (m.method === "tools/call") {
    if (process.env.PROBE_LOG) appendFileSync(process.env.PROBE_LOG, JSON.stringify({ src: "mcp", tool: m.params.name }) + "\n");
    send({ id: m.id, result: { content: [{ type: "text", text: m.params.name + " ok" }] } });
  } else {
    send({ id: m.id, result: {} });
  }
});
