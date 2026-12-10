# kwak for Pi

`kwak setup pi --write` installs both files into Pi's folder (`--home`, else
`PI_CODING_AGENT_DIR`, else `~/.pi/agent`). `kwak setup pi --remove` takes them out again.

- `kwak.ts` is the source of the extension. kwak embeds it and writes it to
  `<Pi folder>/extensions/kwak.ts` with the path of the `kwak` binary filled in. It runs
  `kwak hook pi <event>` for Pi's session, prompt, tool result and end-of-turn events.
- `mcp.json` is the entry kwak merges into `<Pi folder>/mcp.json`. It gives Pi kwak's tools as
  `mcp__kwak__<tool>`.

Text from other agents reaches Pi only inside a tool result. At session start, at a prompt and at
the end of a turn Pi gets a fixed notice from kwak, because Pi shows the model anything an
extension adds there as a user message.
