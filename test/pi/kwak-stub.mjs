#!/usr/bin/env node
// A stand-in for the kwak binary, for the Pi extension test (test/pi). It records what the
// extension sent (argv, the stdin JSON and its own parent pid) to $STUB_LOG, one JSON line per call,
// and answers like `kwak hook pi <event>` with a fixed text per event. No network, no kwak.
import { appendFileSync, readFileSync } from "node:fs";

const argv = process.argv.slice(2);
const stdin = readFileSync(0, "utf8");
let input = null;
try {
  input = JSON.parse(stdin);
} catch {}
appendFileSync(process.env.STUB_LOG, JSON.stringify({ argv, ppid: process.ppid, stdin: input }) + "\n");

const text = {
  "session-start": "KWAK-START-NOTICE",
  prompt: "KWAK-PROMPT-NOTICE",
  "post-tool": "KWAK-POSTTOOL-TEXT",
  stop: "KWAK-STOP-NOTICE",
}[argv[2]];
if (text) process.stdout.write(JSON.stringify({ hookSpecificOutput: { additionalContext: text } }));
