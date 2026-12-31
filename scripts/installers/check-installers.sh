#!/usr/bin/env bash
# Each installer is piped through `curl | bash`, so neither can source a common file at run time.
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"

block() { sed -n '/^# >>> shared: docker-install/,/^# <<< shared: docker-install/{/^# >>>/!p;}' "$1"; }

for f in deploy/install.sh deploy/install-agent.sh deploy/install-runner.sh; do
  bash -n "$f"
  [ -n "$(block "$f")" ] || { echo "$f: no shared docker-install block" >&2; exit 1; }
done

for f in deploy/install-agent.sh deploy/install-runner.sh; do
  diff <(block deploy/install.sh) <(block "$f") || {
    echo "the shared docker-install block differs between deploy/install.sh and $f" >&2
    exit 1
  }
done
echo "installers ok"
