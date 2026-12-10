# Files for manual checks M26 and M27

`docs/manual-checks.md`, M26 and M27, run a real Pi with kwak's extension, a scripted model that
needs no network and no account, and a stand-in for `kwak`. Nothing here is built into kwak or run by
`go test`.

- `fake-provider.ts`: a Pi extension with the model `fake/scripted`. `FAKE_SCRIPT` is one step per
  model call: `tool`, `tool:<name>`, `error` or `text`. It logs the tools each call was given.
- `probe-tool.ts`: a Pi extension with the tool `probe_tool`, which the scripted model calls.
- `kwak`: a shell script that stands in for `kwak hook pi <event>`. It logs each call to
  `$PROBE_LOG` and answers `KWAK_<event>`. As `kwak mcp` it runs `mcp.mjs`.
- `mcp.mjs`: an MCP server with the names of kwak's tools, each answering `<tool> ok` (M27).
- `project-ext.ts`: a project's own Pi extension, which logs when Pi loads it (M27).
- `run.sh`: one Pi run in a throwaway Pi folder, with every `PI_*` variable of the caller removed.
