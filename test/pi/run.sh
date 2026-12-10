#!/usr/bin/env bash
# One Pi run for manual checks M26 and M27, in the current folder:
#   run.sh <Pi folder> <log file> [VAR=value ...] [-- <pi arguments>]
# Without `--` the arguments are `--no-mcp -p hello`. The model is test/pi/fake-provider.ts; no
# network, no account, not billable.
set -u
here="$(cd "$(dirname "$0")" && pwd)"
folder="$1" log="$2"
shift 2
vars=()
while [ $# -gt 0 ] && [ "$1" != "--" ]; do vars+=("$1"); shift; done
if [ $# -gt 0 ]; then shift; else set -- --no-mcp -p hello; fi
unset_pi=()
for v in $(compgen -e | grep '^PI_'); do unset_pi+=(-u "$v"); done
: >"$log"
start=$(date +%s)
env ${unset_pi[@]+"${unset_pi[@]}"} PI_CODING_AGENT_DIR="$folder" PI_OFFLINE=1 PI_SKIP_VERSION_CHECK=1 PI_TELEMETRY=0 \
  PROBE_LOG="$log" FAKE_SCRIPT=text,tool,text ${vars[@]+"${vars[@]}"} \
  timeout 60 pi -e "$here/fake-provider.ts" -e "$here/probe-tool.ts" --provider fake --model scripted "$@" </dev/null
echo "exit $?, $(($(date +%s) - start)) s"
