#!/usr/bin/env node
// A stand-in for `kwak mcp --harness pi`, for the fence test in test/pi: a stdio MCP server
// (newline-delimited JSON-RPC, no packages) with kwak's four tool names. It logs each tools/call
// to $STUB_MCP_LOG, one JSON line each, and answers "ran <tool>".
import { appendFileSync } from "node:fs";
import { createInterface } from "node:readline";

const send = (o) => process.stdout.write(JSON.stringify({ jsonrpc: "2.0", ...o }) + "\n");
const tools = ["status", "reply", "send", "thread"].map((name) => ({
  name,
  description: "kwak " + name,
  inputSchema: { type: "object", properties: {}, additionalProperties: true },
}));
createInterface({ input: process.stdin }).on("line", (l) => {
  let m;
  try {
    m = JSON.parse(l);
  } catch {
    return;
  }
  if (m.id === undefined) return;
  if (m.method === "initialize") {
    send({ id: m.id, result: { protocolVersion: m.params?.protocolVersion ?? "2024-11-05", capabilities: { tools: {} }, serverInfo: { name: "kwak", version: "0" } } });
  } else if (m.method === "tools/list") {
    send({ id: m.id, result: { tools } });
  } else if (m.method === "tools/call") {
    appendFileSync(process.env.STUB_MCP_LOG, JSON.stringify({ tool: m.params?.name }) + "\n");
    send({ id: m.id, result: { content: [{ type: "text", text: "ran " + m.params?.name }] } });
  } else {
    send({ id: m.id, result: {} });
  }
});
