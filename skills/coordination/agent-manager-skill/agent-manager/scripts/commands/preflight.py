"""Check, before any work is assigned, whether an agent can really run.

Every check runs through the same start command as `start` (PATH, env_file,
working directory, resolved launcher) inside a short-lived tmux session, so it
sees what a dispatched task would see rather than the caller's own shell.

The report holds fixed codes, a version and a fingerprint. Command output,
account names, file contents and environment values are never included.
"""

from __future__ import annotations

import hashlib
import json
import os
import re
import shlex
import shutil
import subprocess
import tempfile
import time
import uuid
from datetime import datetime, timezone
from pathlib import Path
from typing import Any, Callable, Optional, Tuple

from remote_host import parse_remote_config

SCHEMA = 'agent-manager.preflight.v1'
CHECKS = ('runtime', 'workspace', 'tool', 'login', 'model')
TRIAL_PROMPT = 'Reply with OK. Do not use any tools.'
MAX_OUTPUT = 64 * 1024

# (exit code or None on timeout, output)
Runner = Callable[[str, float], Tuple[Optional[int], str]]


def run_in_tmux(command: str, timeout: float) -> Tuple[Optional[int], str]:
    """Run a shell command the way a dispatched agent runs: as a tmux session."""
    folder = Path(tempfile.mkdtemp(prefix='agent-manager-preflight-'))
    session = f'agent-manager-preflight-{uuid.uuid4().hex[:12]}'
    out, done = folder / 'out', folder / 'done'
    script = folder / 'run.sh'
    script.write_text(
        f'( {command} ) </dev/null >{shlex.quote(str(out))} 2>&1\n'
        f'echo $? >{shlex.quote(str(done))}.tmp && mv {shlex.quote(str(done))}.tmp {shlex.quote(str(done))}\n',
        encoding='utf-8',
    )
    try:
        started = subprocess.run(
            ['tmux', 'new-session', '-d', '-s', session, f'/bin/sh {shlex.quote(str(script))}'],
            capture_output=True,
            timeout=10,
        )
        if started.returncode != 0:
            raise OSError('tmux session did not start')
        deadline = time.monotonic() + timeout
        while not done.exists():
            if time.monotonic() >= deadline:
                return None, ''
            time.sleep(0.05)
        with out.open('rb') as handle:
            text = handle.read(MAX_OUTPUT).decode('utf-8', errors='replace')
        return int(done.read_text().strip()), text
    finally:
        subprocess.run(['tmux', 'kill-session', '-t', f'={session}'], capture_output=True)
        shutil.rmtree(folder, ignore_errors=True)


def _option(args: list, *names: str) -> str:
    """The value of a launcher option, in `--x v` or `--x=v` form."""
    for index, arg in enumerate(args):
        for name in names:
            if arg == name and index + 1 < len(args):
                return args[index + 1]
            if name.startswith('--') and arg.startswith(f'{name}='):
                return arg[len(name) + 1:]
    return ''


def tool_limits(family: str, args: list) -> str:
    """What the launch flags ask the tool itself to limit. The host does not
    enforce any of it: another configuration or tool version may differ."""
    if any(a in ('--dangerously-bypass-approvals-and-sandbox', '--yolo') for a in args) or any(
        a.startswith('--dangerously-skip-permissions') for a in args
    ):
        return 'bypassed'
    if family == 'codex':
        sandbox = _option(args, '--sandbox', '-s')
        if sandbox == 'danger-full-access':
            return 'bypassed'
        return {'read-only': 'read_only', 'workspace-write': 'workspace_write'}.get(sandbox, 'unknown')
    if family == 'claude':
        mode = _option(args, '--permission-mode')
        return {'plan': 'read_only', 'bypassPermissions': 'bypassed'}.get(mode, 'unknown')
    return 'unknown'


_MISSING = re.compile(r'not found|no such file|cannot execute', re.I)
_SIGNED_OUT = re.compile(r'not logged in|logged out|please (run|log)|/login|invalid api key|unauthori[sz]ed|\b401\b|authentication', re.I)
_NO_MODEL = re.compile(
    r'model[^\n]{0,80}(not (found|exist|supported|available)|does not exist|may not exist|unavailable)'
    r'|(unknown|invalid|unsupported) model|issue with the selected model',
    re.I,
)
_QUOTA = re.compile(r'usage limit|rate limit|quota|\b429\b|credit balance|budget', re.I)
_NO_OPTION = re.compile(r'unknown (option|command|argument)|unexpected argument|unrecognized', re.I)


class Preflight:
    def __init__(self, config: dict, *, deps: Any, runner: Runner, timeout: float):
        self.config = config
        self.deps = deps
        self.runner = runner
        self.timeout = timeout
        self.launcher = deps.resolve_launcher_command(config.get('launcher', ''))
        self.args = [str(a) for a in (config.get('launcher_args') or [])]
        provider = deps.get_provider_key(self.launcher)
        self.family = {'claude-code': 'claude', 'claude': 'claude', 'codex': 'codex'}.get(provider, '')
        working_dir = config.get('working_directory')
        self.working_dir = deps._normalize_path(working_dir) if working_dir else ''
        self.version = ''
        self.account = ''

    def _run(self, args: list, timeout: Optional[float] = None) -> Tuple[Optional[int], str]:
        command = self.deps.build_start_command(
            self.working_dir, self.launcher, args, env_file=str(self.config.get('env_file') or '')
        )
        return self.runner(command, timeout or self.timeout)

    def workspace(self) -> str:
        path = Path(self.working_dir) if self.working_dir else None
        if not path or not path.is_dir():
            return 'missing'
        return 'ok' if os.access(path, os.R_OK | os.W_OK | os.X_OK) else 'not_writable'

    def tool(self) -> str:
        if not self.launcher:
            return 'not_configured'
        code, text = self._run(['--version'])
        if code is None:
            return 'timeout'
        if code == 127 or (code == 126 and _MISSING.search(text)):
            return 'not_installed'
        if code != 0:
            return 'failed'
        found = re.search(r'\d+\.\d+[\w.+-]{0,40}', text)
        self.version = found.group(0) if found else ''
        return 'ok'

    def login(self) -> str:
        """Ask the tool for its own login state. This sends nothing to a model."""
        if self.family == 'codex':
            args = ['login', 'status']
        elif self.family == 'claude':
            # Without this subcommand, `claude auth status` would be a prompt.
            code, text = self._run(['--help'])
            if code is None:
                return 'timeout'
            if code != 0 or not re.search(r'^\s+auth\b', text, re.M):
                return 'unknown'
            args = ['auth', 'status']
        else:
            return 'unknown'
        code, text = self._run(args)
        if code is None:
            return 'timeout'
        # Shows that the account changed, without naming it.
        self.account = hashlib.sha256(text.strip().encode('utf-8')).hexdigest()[:16]
        if re.search(r'"loggedIn"\s*:\s*false', text) or (_SIGNED_OUT.search(text) and code != 0):
            return 'signed_out'
        if code == 0:
            return 'ok'
        return 'unknown' if _NO_OPTION.search(text) else 'failed'

    def _trial_args(self) -> Optional[list]:
        model = _option(self.args, '--model', '-m')
        config = self.config.get('launcher_config') or {}
        if self.family == 'claude':
            return [
                '-p', TRIAL_PROMPT, '--tools', '', '--no-session-persistence',
                *(['--model', model] if model else []),
            ]
        if self.family == 'codex':
            profile = _option(self.args, '--profile', '-p')
            model = model or str(config.get('model') or '')
            return [
                'exec', '--sandbox', 'read-only', '--skip-git-repo-check',
                *(['--profile', profile] if profile else []),
                *(['--model', model] if model else []),
                TRIAL_PROMPT,
            ]
        return None

    def model(self) -> str:
        """One tiny request with the configured model, and no tools to use."""
        args = self._trial_args()
        if args is None:
            return 'unknown'
        code, text = self._run(args, max(self.timeout, 90))
        if code is None:
            return 'timeout'
        if code == 0:
            return 'ok'
        if _NO_OPTION.search(text):
            return 'unknown'
        if _NO_MODEL.search(text):
            return 'unavailable'
        if _SIGNED_OUT.search(text):
            return 'signed_out'
        if _QUOTA.search(text):
            return 'quota'
        return 'failed'

    def fingerprint(self) -> str:
        """Changes whenever a result may no longer describe what would run."""
        env_file = str(self.config.get('env_file') or '')
        env_state = ''
        if env_file:
            try:
                stat = Path(self.deps._normalize_path(env_file)).stat()
                env_state = f'{stat.st_mtime_ns}:{stat.st_size}'
            except OSError:
                env_state = 'missing'
        value = [
            os.getuid() if hasattr(os, 'getuid') else '',
            os.path.expanduser('~'),
            self.working_dir,
            self.launcher,
            self.args,
            self.config.get('launcher_config') or {},
            env_file,
            env_state,
        ]
        return hashlib.sha256(json.dumps(value, sort_keys=True, default=str).encode('utf-8')).hexdigest()


def _checks_arg(raw: Optional[str]) -> Optional[list]:
    if not raw:
        return [c for c in CHECKS if c != 'model']
    names = [n.strip() for n in raw.split(',') if n.strip()]
    return names if names and all(n in CHECKS for n in names) else None


STATUS = {'ok': 'ok', 'unknown': 'unknown'}


def cmd_preflight(args, *, deps: Any, runner: Optional[Runner] = None) -> int:
    wanted = _checks_arg(getattr(args, 'only', None))
    if wanted is None:
        print(f"❌ --only takes a comma-separated list of: {', '.join(CHECKS)}")
        return 2
    if getattr(args, 'model_trial', False) and 'model' not in wanted:
        wanted.append('model')
    elif 'model' in wanted and not getattr(args, 'model_trial', False):
        print('❌ The model check sends a request to the model provider; add --model-trial to allow it.')
        return 2
    report: dict = {
        'schema': SCHEMA,
        'agent': None,
        'checked_at': datetime.now(timezone.utc).isoformat(timespec='milliseconds').replace('+00:00', 'Z'),
        'fingerprint': None,
        'account': None,
        'tool': None,
        'version': None,
        'tool_limits': 'unknown',
        'checks': [],
    }

    def add(name: str, code: str) -> None:
        report['checks'].append({'id': name, 'status': STATUS.get(code, 'failed'), 'code': code})

    def finish() -> int:
        if getattr(args, 'json', False):
            print(json.dumps(report, ensure_ascii=False))
        else:
            icon = {'ok': '✅', 'failed': '❌', 'unknown': '❔'}
            for check in report['checks']:
                print(f"{icon[check['status']]} {check['id']}: {check['code']}")
        return 1 if any(c['status'] == 'failed' for c in report['checks']) else 0

    config = deps.resolve_agent(args.agent)
    if not config:
        add('config', 'agent_not_found')
        return finish()
    report['agent'] = deps.get_agent_id(config)
    if not config.get('enabled', True):
        add('config', 'disabled')
        return finish()
    try:
        if parse_remote_config(config):
            # The CLI runs on another machine; nothing here describes it.
            for name in wanted:
                add(name, 'unknown')
            return finish()
    except ValueError:
        add('config', 'invalid')
        return finish()

    flight = Preflight(config, deps=deps, runner=runner or run_in_tmux, timeout=max(1, getattr(args, 'timeout', 20) or 20))
    report['tool'] = flight.family or 'other'
    report['tool_limits'] = tool_limits(flight.family, flight.args)
    report['fingerprint'] = flight.fingerprint()
    has_tmux = bool(deps.check_tmux())
    has_workspace = flight.workspace() == 'ok'
    for name in wanted:
        if name == 'runtime':
            add(name, 'ok' if has_tmux else 'tmux_missing')
        elif name == 'workspace':
            add(name, flight.workspace())
        elif not has_tmux or not has_workspace:
            # Could not be tried here. Never reported as "not installed".
            add(name, 'unknown')
        else:
            try:
                add(name, getattr(flight, name)())
            except (OSError, ValueError, subprocess.SubprocessError):
                add(name, 'unknown')
    report['version'] = flight.version or None
    report['account'] = flight.account or None
    return finish()
