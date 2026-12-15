#!/usr/bin/env bash
# Register a per-user Linux worker with an existing envd coordinator.
set -euo pipefail
umask 077
export LC_ALL=C

die() { printf 'error: %s\n' "$*" >&2; exit 1; }
usage="Usage: register-worker.sh [--enable-shell|--disable-shell] COORDINATOR_HOST[:PORT] [WORKER_NAME]"
mode=default
case ${1:-} in
  --enable-shell) mode=enable; shift ;;
  --disable-shell) mode=disable; shift ;;
esac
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
if [[ $mode == enable ]]; then
  (( EUID != 0 )) || die "Run as an unprivileged worker user"
  echo "WARNING: $host can run arbitrary unsigned commands as $(id -un), including shell, restart and kill." >&2
fi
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

# Recognize only the two exact configurations owned by this installer.
# Never rewrite a customized config, the coordinator URL or the control key.
sed 's/^  allow_shell: false$/  allow_shell: true/' "$tmp/worker.yaml" > "$tmp/shell.yaml"
printf 'security:\n  require_signed_commands: false\n' >> "$tmp/shell.yaml"
config="$dir/worker.yaml"
[[ ! -L $config && ! -L $units/$unit ]] || die "Refusing symlinked config or unit"
if [[ -e $units/$unit ]]; then
  cmp -s "$tmp/$unit" "$units/$unit" || die "Refusing to overwrite $units/$unit"
fi
if [[ -e $config ]] && ! cmp -s "$tmp/worker.yaml" "$config"; then
  cmp -s "$tmp/shell.yaml" "$config" || die "Refusing to overwrite $config"
  [[ $mode != default ]] || die "Shell enabled. Specify --disable-shell or --enable-shell"
fi
if [[ $mode == enable ]]; then
  mv "$tmp/shell.yaml" "$tmp/worker.yaml"
fi

# Older installations may still have the signed-only binary.
if [[ ! -x $dir/envd || $mode == enable ]]; then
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
mv "$tmp/worker.yaml" "$config"
[[ -e $units/$unit ]] || mv "$tmp/$unit" "$units/$unit"
systemctl --user daemon-reload
if [[ $mode == default ]]; then
  systemctl --user enable --now "$unit"
else
  systemctl --user enable "$unit"
  systemctl --user restart "$unit"
fi
systemctl --user is-active --quiet "$unit"
printf 'Worker started. Verify %s is online in Agent Console at %s.\n' "$name" "$host"
printf 'Logs: journalctl --user -u %s -f\n' "$unit"
