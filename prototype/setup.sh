#!/usr/bin/env bash
# One-time setup of the local prototype: Synapse + mautrix-whatsapp + matrix-mcp.
# Everything lands in prototype/.state (git-ignored). Needs python3, go, gcc, git.
set -euo pipefail
cd "$(dirname "$0")"
DOMAIN=${DOMAIN:-sandbox.local}
ADMIN=${ADMIN:-claude}
ST=$PWD/.state
mkdir -p "$ST" && cd "$ST"

echo "== python envs"
[ -d venv ] || python3 -m venv venv
venv/bin/pip install -q matrix-synapse "matrix-mcp==0.10.0" fastmcp "qrcode[pil]" pyyaml

echo "== synapse ($DOMAIN, 127.0.0.1:8008, sqlite)"
if [ ! -f homeserver.yaml ]; then
  venv/bin/python -m synapse.app.homeserver --server-name "$DOMAIN" --config-path homeserver.yaml \
    --data-directory data --generate-config --report-stats=no
  sed -i 's/bind_addresses: \[.*\]/bind_addresses: ["127.0.0.1"]/; /^    - ::1$/d' homeserver.yaml
  cat >> homeserver.yaml <<YAML
enable_registration: false
suppress_key_server_warning: true
trusted_key_servers: []
app_service_config_files: ["$ST/wa/registration.yaml"]
YAML
fi

echo "== mautrix-whatsapp (built from source; CGO is required for sqlite)"
mkdir -p wa src
[ -d src/whatsapp ] || git clone --depth 1 https://github.com/mautrix/whatsapp src/whatsapp
[ -x wa/mautrix-whatsapp ] || (cd src/whatsapp && GOTOOLCHAIN=auto CGO_ENABLED=1 \
  go build -tags goolm -o "$ST/wa/mautrix-whatsapp" ./cmd/mautrix-whatsapp)
if [ ! -f wa/registration.yaml ]; then
  (cd wa && ./mautrix-whatsapp -e)
  venv/bin/python ../patch_bridge_config.py wa/config.yaml "$DOMAIN" "$ADMIN"
  (cd wa && ./mautrix-whatsapp -g -c config.yaml -r registration.yaml)
fi

echo "== start synapse, create @$ADMIN:$DOMAIN, log matrix-mcp in"
../start.sh synapse
if [ ! -f account.txt ]; then
  ( umask 077; PW=$(python3 -c "import secrets;print(secrets.token_urlsafe(16))")
    printf 'user: @%s:%s\npassword: %s\n' "$ADMIN" "$DOMAIN" "$PW" > account.txt
    venv/bin/register_new_matrix_user -c homeserver.yaml -u "$ADMIN" -p "$PW" -a http://127.0.0.1:8008
    HOME=$ST/home PYTHONPATH=../proxyshim venv/bin/matrix-mcp auth password http://127.0.0.1:8008 "$ADMIN" --password "$PW" )
fi
echo "Done. Next: ./start.sh, then scripts/login_phone.py +<number>"
