#!/usr/bin/env bash
# Exercise installer behavior without touching a running user manager or network.
set -euo pipefail
cd "$(dirname "$0")"
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
export HOME="$tmp" XDG_CONFIG_HOME="$tmp/.config" PATH="$tmp:$PATH"
export ENVD_BINARY=/bin/true
cat > "$tmp/systemctl" <<'EOF'
#!/bin/sh
echo "$*" >> "$HOME/calls"
EOF
chmod +x "$tmp/systemctl"

reject() {
  if bash register-worker.sh "$@" 2>/dev/null; then
    echo "Unexpected success for $*" >&2
    exit 1
  fi
}
reject
reject 'example.org/path'
reject 'example.org:65536'
reject example.org $'bad\nname'
[[ ! -e $tmp/calls ]]

bash register-worker.sh example.org:443 node-1
dir="$HOME/.local/share/envd-worker"
grep -Fxq '  url: "wss://example.org:443/coord/ws"' "$dir/worker.yaml"
grep -Fxq '  hostname: "node-1"' "$dir/worker.yaml"
grep -Fxq '  allow_shell: false' "$dir/worker.yaml"
grep -Fxq -- '--user enable --now envd-worker.service' "$tmp/calls"
echo preserved > "$dir/control.key"
bash register-worker.sh example.org:443 node-1
reject other.example.org node-1
reject example.org:443 node-2
grep -Fxq preserved "$dir/control.key"
grep -Fxq '  hostname: "node-1"' "$dir/worker.yaml"

if (( EUID != 0 )); then
  cp "$dir/worker.yaml" "$tmp/original.yaml"
  reject --enable-shell other.example.org node-1
  ENVD_BINARY=/bin/false bash register-worker.sh --enable-shell example.org:443 node-1
  cmp /bin/false "$dir/envd"
  grep -Fxq '  allow_shell: true' "$dir/worker.yaml"
  grep -Fxq '  require_signed_commands: false' "$dir/worker.yaml"
  grep -Fxq -- '--user restart envd-worker.service' "$tmp/calls"
  reject example.org:443 node-1
  bash register-worker.sh --disable-shell example.org:443 node-1
  cmp "$tmp/original.yaml" "$dir/worker.yaml"
  grep -Fxq preserved "$dir/control.key"
  echo '# local edit' >> "$dir/worker.yaml"
  reject --enable-shell example.org:443 node-1
else
  reject --enable-shell example.org:443 node-1
fi

export HOME="$tmp/default-name" XDG_CONFIG_HOME="$tmp/default-name/.config"
mkdir -p "$HOME"
bash register-worker.sh coord.example.org
grep -Fxq "  hostname: \"$(hostname)\"" "$HOME/.local/share/envd-worker/worker.yaml"
