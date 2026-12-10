# kwak for Pi

These files connect a [Pi](https://pi.dev) session to kwak. Install them with `kwak setup pi --write`,
not by hand. Setup writes into the Pi agent dir: `$PI_CODING_AGENT_DIR` when it is set, else
`~/.pi/agent`. Run it once in every Pi environment you use (spec 6.5).

| File | What it is |
| --- | --- |
| `kwak.ts` | The Pi extension. It runs `kwak hook pi <event>` and hands kwak's notices and messages to Pi. |
| `mcp.json` | An example of the `kwak` server entry that setup merges into `<agent dir>/mcp.json`. |
| `pi.go` | Embeds `kwak.ts` into the kwak binary. |

## Which side is the source

`kwak.ts` in this folder is the source. The binary embeds it (`pi.go`, `//go:embed`), and
`kwak setup pi --write` writes it with `KWAK_EXE` replaced by the absolute path of the kwak that ran
setup. So edit `kwak.ts` here, never the copy in an agent dir.

This is the opposite of `integrations/codex`, whose files are rendered by `kwak setup codex` and only
checked against the repo. `TestPiIntegrationFiles` in `internal/setup` checks that `kwak.ts` and
`mcp.json` here equal what setup renders for the placeholder path `/home/<you>/go/bin/kwak`.

The Nix package ships `kwak.ts` and `mcp.json` in `share/kwak/pi`.

## Who owns `extensions/kwak.ts`

Setup treats an extension file as kwak's only when its first line is exactly
`// kwak-managed-pi-extension v1`. That line is a marker of its own: the prose below it can change
without making setup lose track of files it wrote. The prose line that earlier builds of this
branch wrote first is also accepted, so those files are still updated and removed by setup. Any
other first line means the file is yours, and setup leaves it alone.

The extension sends the Pi agent dir as an absolute, clean path (`path.resolve`), because the
listener keeps only that form.
