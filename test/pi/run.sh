#!/usr/bin/env bash
# One Pi run for manual check M26: usage run.sh <Pi folder> <log file> [VAR=value ...]
# The model is test/pi/fake-provider.ts; no network, no account, not billable.
set -u
here="$(cd "$(dirname "$0")" && pwd)"
folder="$1" log="$2"
shift 2
unset_pi=()
for v in $(compgen -e | grep '^PI_'); do unset_pi+=(-u "$v"); done
: >"$log"
start=$(date +%s)
env "${unset_pi[@]}" PI_CODING_AGENT_DIR="$folder" PI_OFFLINE=1 PI_SKIP_VERSION_CHECK=1 PI_TELEMETRY=0 \
  PROBE_LOG="$log" FAKE_SCRIPT=text,tool,text "$@" \
  timeout 60 pi -e "$here/fake-provider.ts" -e "$here/probe-tool.ts" --provider fake --model scripted --no-mcp -p hello </dev/null
echo "exit $?, $(($(date +%s) - start)) s"
