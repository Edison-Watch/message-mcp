#!/usr/bin/env bash
# Start (or restart) the local stack: ./start.sh [synapse|bridge|all]
set -euo pipefail
cd "$(dirname "$0")/.state"
what=${1:-all}
if [[ $what == synapse || $what == all ]]; then
  if ! curl -sf -o /dev/null http://127.0.0.1:8008/_matrix/client/versions; then
    rm -f data/homeserver.pid
    venv/bin/python -m synapse.app.homeserver -c homeserver.yaml --daemonize
    for _ in $(seq 30); do curl -sf -o /dev/null http://127.0.0.1:8008/_matrix/client/versions && break; sleep 1; done
  fi
  echo "synapse: up"
fi
if [[ $what == bridge || $what == all ]]; then
  pkill -f "mautrix-whatsapp -c config.yaml" || true
  (cd wa && nohup ./mautrix-whatsapp -c config.yaml >> bridge.log 2>&1 &)
  sleep 5; grep -q "Bridge started" wa/bridge.log && echo "bridge: up" || echo "bridge: check .state/wa/bridge.log"
fi
