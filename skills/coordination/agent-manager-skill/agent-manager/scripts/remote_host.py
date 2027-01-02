"""Run an agent's CLI on another machine over SSH.

An agent config may carry a ``remote`` block::

    remote:
      ssh: user@host            # any destination `ssh` accepts, incl. ~/.ssh/config aliases
      ssh_args: ["-p", "2222"]  # optional extra ssh options

The tmux session still lives on the local machine, so send/monitor/status work
unchanged; only the CLI process runs on the remote host. ``working_directory``
is a path on the remote host (``~`` and ``~/...`` expand to the remote $HOME).

Things that need the CLI's local files are skipped for remote agents: provider
session tracking/restore, the Codex full-speed Stop hook, and the local
AGENTS.md probe. System prompts are passed inline on the command line instead
of through local prompt files.
"""

from __future__ import annotations

import shlex
from typing import Any, Optional

PATH_EXPORT = 'export PATH="$HOME/.cursor/bin:$HOME/.local/bin:$HOME/bin:$PATH"'

# Batch mode keeps a missing key or unknown host from hanging the tmux pane on
# a password/fingerprint prompt; -tt gives the interactive CLI a TTY.
DEFAULT_SSH_OPTIONS = ['-tt', '-o', 'BatchMode=yes', '-o', 'ServerAliveInterval=30']


def parse_remote_config(agent_config: dict) -> Optional[dict]:
    """Return ``{'ssh': str, 'ssh_args': list[str]}`` or None for local agents.

    Raises ValueError for a malformed ``remote`` block.
    """
    remote = agent_config.get('remote')
    if remote in (None, '', {}):
        return None
    if not isinstance(remote, dict):
        raise ValueError("Invalid 'remote' in agent config (expected a mapping with 'ssh')")
    destination = str(remote.get('ssh') or '').strip()
    if not destination:
        raise ValueError("Invalid 'remote' in agent config: 'remote.ssh' is required")
    if destination.startswith('-') or any(ch.isspace() for ch in destination):
        raise ValueError(f"Invalid 'remote.ssh' destination: {destination!r}")
    ssh_args = remote.get('ssh_args') or []
    if not isinstance(ssh_args, list):
        raise ValueError("Invalid 'remote.ssh_args' in agent config (expected a list)")
    return {'ssh': destination, 'ssh_args': [str(arg) for arg in ssh_args]}


def quote_remote_path(path: str) -> str:
    """Shell-quote a remote path while keeping a leading ``~`` expandable."""
    path = str(path)
    if path == '~':
        return '"$HOME"'
    if path.startswith('~/'):
        rest = path[2:]
        return '"$HOME"/' + shlex.quote(rest) if rest else '"$HOME"'
    return shlex.quote(path)


def build_remote_inner_command(
    working_dir: str,
    launcher: str,
    launcher_args: list[Any],
    env_file: str = "",
) -> str:
    """The command the remote login shell runs (mirrors build_start_command).

    ``env_file`` is a path on the remote host, sourced there before launch.
    """
    cmd_parts = [launcher] + list(launcher_args or [])
    exec_part = " ".join(shlex.quote(str(part)) for part in cmd_parts if part is not None and str(part) != "")
    parts = [PATH_EXPORT]
    if env_file:
        parts.append(f"set -a && . {quote_remote_path(env_file)} && set +a")
    parts.extend([f"cd {quote_remote_path(working_dir)}", f"exec {exec_part}"])
    return " && ".join(parts)


def wrap_ssh_command(remote: dict, inner_command: str) -> str:
    """Wrap a remote shell command into the local ssh command tmux will run."""
    parts = ['ssh'] + DEFAULT_SSH_OPTIONS + list(remote.get('ssh_args') or []) + [remote['ssh']]
    return " ".join(shlex.quote(part) for part in parts) + " " + shlex.quote(inner_command)
