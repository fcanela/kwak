# Files for manual check M26

`docs/manual-checks.md`, M26, runs a real Pi with kwak's extension, a scripted model that needs no
network and no account, and a stand-in for `kwak`. Nothing here is built into kwak or run by
`go test`.

- `fake-provider.ts`: a Pi extension with the model `fake/scripted`. `FAKE_SCRIPT` is one step per
  model call, `tool` or `text`.
- `probe-tool.ts`: a Pi extension with the tool `probe_tool`, which the scripted model calls.
- `kwak`: a shell script that stands in for `kwak hook pi <event>`. It logs each call to
  `$PROBE_LOG` and answers `KWAK_<event>`.
- `run.sh`: one Pi run in a throwaway Pi folder, with every `PI_*` variable of the caller removed.
