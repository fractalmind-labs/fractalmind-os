#!/usr/bin/env bash
# Register a per-user Linux worker with an existing envd coordinator.
set -euo pipefail
umask 077
export LC_ALL=C

die() { printf 'error: %s\n' "$*" >&2; exit 1; }
usage="Usage: register-worker.sh COORDINATOR_HOST[:PORT] [WORKER_NAME]"
[[ $# == 1 || $# == 2 ]] || die "$usage"
host=$1
name=${2-$(hostname)}
[[ $host =~ ^[a-zA-Z0-9][a-zA-Z0-9.-]*(:[0-9]{1,5})?$ ]] || die "$usage"
if [[ $host == *:* ]]; then
  port=${host##*:}
  (( 10#$port >= 1 && 10#$port <= 65535 )) || die "Invalid port"
fi
[[ $name =~ ^[a-zA-Z0-9][a-zA-Z0-9._-]*$ ]] || die "Invalid worker name"
[[ $(uname -s) == Linux ]] || die "Linux with user systemd required"
systemctl --user show-environment >/dev/null || die "Log in as the worker user with a systemd session"

dir="$HOME/.local/share/envd-worker"
unit=envd-worker.service
units="${XDG_CONFIG_HOME:-$HOME/.config}/systemd/user"
mkdir -p "$dir" "$units"
tmp=$(mktemp -d "$dir/.setup.XXXXXXXX")
trap 'rm -rf -- "$tmp"' EXIT

cat > "$tmp/worker.yaml" <<EOF
identity:
  hostname: "$name"
roles:
  coordinator: false
  relay: false
  stun_server: false
agents:
  allow_shell: false
  auto_restart: false
sui:
  enabled: false
  keypair_path: ./control.key
gateway:
  url: "wss://$host/coord/ws"
EOF
cat > "$tmp/$unit" <<'EOF'
[Unit]
Description=envd coordinator worker

[Service]
WorkingDirectory=%h/.local/share/envd-worker
ExecStart="%h/.local/share/envd-worker/envd" --config worker.yaml
Restart=on-failure
RestartSec=5
UMask=0077

[Install]
WantedBy=default.target
EOF

# A rerun may resume setup but must never redirect an existing identity.
for path in "$dir/worker.yaml" "$units/$unit"; do
  if [[ -e $path || -L $path ]]; then
    cmp -s "$tmp/${path##*/}" "$path" || die "Refusing to overwrite $path"
  fi
done
if [[ ! -x $dir/envd ]]; then
  if [[ -n ${ENVD_BINARY:-} ]]; then
    install -m 700 "$ENVD_BINARY" "$tmp/envd"
  else
    command -v go >/dev/null || die "Install Go 1.25+ or set ENVD_BINARY"
    git clone --quiet --depth 1 --filter=blob:none --sparse --branch main \
      https://github.com/fractalmind-labs/fractalmind-os.git "$tmp/src"
    git -C "$tmp/src" sparse-checkout set runtime/fractalmind-envd
    (cd "$tmp/src/runtime/fractalmind-envd" &&
      GOWORK=off CGO_ENABLED=0 go build -trimpath -o "$tmp/envd" ./cmd/envd)
  fi
  mv "$tmp/envd" "$dir/envd"
fi
[[ -e $dir/worker.yaml ]] || mv "$tmp/worker.yaml" "$dir/worker.yaml"
[[ -e $units/$unit ]] || mv "$tmp/$unit" "$units/$unit"
systemctl --user daemon-reload
systemctl --user enable --now "$unit"
systemctl --user is-active --quiet "$unit"
printf 'Worker started. Verify %s is online in Agent Console at %s.\n' "$name" "$host"
printf 'Logs: journalctl --user -u %s -f\n' "$unit"
