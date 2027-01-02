from __future__ import annotations

import argparse
import io
import shlex
import sys
import tempfile
import unittest
from contextlib import redirect_stdout
from pathlib import Path
from unittest.mock import patch


SCRIPTS_DIR = Path(__file__).resolve().parents[1]
if str(SCRIPTS_DIR) not in sys.path:
    sys.path.insert(0, str(SCRIPTS_DIR))
if str(SCRIPTS_DIR.parent) not in sys.path:
    sys.path.insert(0, str(SCRIPTS_DIR.parent))

import main  # noqa: E402
from agent_config import parse_agent_file  # noqa: E402
from remote_host import (  # noqa: E402
    build_remote_inner_command,
    parse_remote_config,
    quote_remote_path,
    wrap_ssh_command,
)


AGENT_FILE = """---
name: astra-1
description: Codex worker on a remote Linux box
working_directory: ~/astra-1
launcher: codex
launcher_args:
  - --model
  - gpt-6.3-astra
  - -c
  - model_reasoning_effort="xhigh"
remote:
  ssh: elliot245@ubuntu@orb
  ssh_args:
    - -p
    - "2222"
heartbeat:
  enabled: false
---

# Astra 1

You are a remote worker.
"""


class RemoteConfigTests(unittest.TestCase):
    def test_local_agents_have_no_remote(self):
        self.assertIsNone(parse_remote_config({}))
        self.assertIsNone(parse_remote_config({'remote': None}))

    def test_parses_destination_and_args(self):
        remote = parse_remote_config({'remote': {'ssh': 'me@box', 'ssh_args': ['-p', 2222]}})
        self.assertEqual(remote, {'ssh': 'me@box', 'ssh_args': ['-p', '2222']})

    def test_rejects_bad_blocks(self):
        for bad in ('me@box', {'ssh': ''}, {'ssh': '-oProxyCommand=x'}, {'ssh': 'a b'},
                    {'ssh': 'me@box', 'ssh_args': '-p 22'}):
            with self.subTest(bad=bad), self.assertRaises(ValueError):
                parse_remote_config({'remote': bad})

    def test_agent_file_frontmatter_round_trip(self):
        with tempfile.TemporaryDirectory() as tmpdir:
            path = Path(tmpdir) / 'EMP_0099.md'
            path.write_text(AGENT_FILE, encoding='utf-8')
            config = parse_agent_file(path)
        self.assertEqual(
            parse_remote_config(config),
            {'ssh': 'elliot245@ubuntu@orb', 'ssh_args': ['-p', '2222']},
        )
        self.assertEqual(config['working_directory'], '~/astra-1')


class RemoteCommandTests(unittest.TestCase):
    def test_tilde_paths_expand_on_the_remote(self):
        self.assertEqual(quote_remote_path('~'), '"$HOME"')
        self.assertEqual(quote_remote_path('~/astra 1'), '"$HOME"/\'astra 1\'')
        self.assertEqual(quote_remote_path('/srv/work'), '/srv/work')

    def test_ssh_wrapper_runs_inner_command_verbatim_on_remote(self):
        inner = build_remote_inner_command('~/astra-1', 'codex', ['--model', 'gpt-6.3-astra', '-c', 'x="y z"'])
        command = wrap_ssh_command({'ssh': 'me@box', 'ssh_args': []}, inner)
        argv = shlex.split(command)
        self.assertEqual(argv[0], 'ssh')
        self.assertIn('-tt', argv)
        self.assertIn('BatchMode=yes', argv)
        self.assertEqual(argv[-2], 'me@box')
        self.assertEqual(argv[-1], inner)
        self.assertIn('cd "$HOME"/astra-1 && exec codex --model gpt-6.3-astra -c \'x="y z"\'', inner)


    def test_env_file_is_sourced_on_the_remote(self):
        inner = build_remote_inner_command('~/w', 'codex', [], env_file='~/.config/agent.env')
        self.assertIn('set -a && . "$HOME"/.config/agent.env && set +a && cd "$HOME"/w', inner)


class RemoteStartTests(unittest.TestCase):
    def test_start_wraps_cli_in_ssh_and_skips_local_provider_state(self):
        args = argparse.Namespace(agent='EMP_0099', working_dir=None, restore=True, tmux_layout='sessions')
        with tempfile.TemporaryDirectory() as tmpdir:
            path = Path(tmpdir) / 'EMP_0099.md'
            path.write_text(AGENT_FILE, encoding='utf-8')
            agent_config = parse_agent_file(path)
            session_calls = {'n': 0}
            started = []

            def session_exists(_agent_id):
                session_calls['n'] += 1
                return session_calls['n'] > 1

            def start_session(agent_id, command, layout='sessions'):
                started.append(command)
                return True

            with patch('main.check_tmux', return_value=True), \
                 patch('main.resolve_agent', return_value=agent_config), \
                 patch('main.session_exists', side_effect=session_exists), \
                 patch('main.get_repo_root', return_value=Path(tmpdir)), \
                 patch('main.resolve_launcher_command', side_effect=AssertionError('resolved locally')), \
                 patch('main._snapshot_provider_sessions', side_effect=AssertionError('local snapshot')), \
                 patch('main._find_new_provider_session_id_with_retry', side_effect=AssertionError('local discovery')), \
                 patch('main._sync_codex_fullspeed_stop_hook', side_effect=AssertionError('local hook')), \
                 patch('main.start_session', side_effect=start_session), \
                 patch('main.get_session_info', return_value={'session': 'agent-emp-0099', 'mode': 'sessions'}), \
                 patch('main.wait_for_prompt', return_value=True), \
                 patch('main.wait_for_agent_ready', return_value=True):
                output = io.StringIO()
                with redirect_stdout(output):
                    rc = main.cmd_start(args)

        text = output.getvalue()
        self.assertEqual(rc, 0, text)
        self.assertIn('Remote: elliot245@ubuntu@orb', text)
        self.assertEqual(len(started), 1)
        argv = shlex.split(started[0])
        self.assertEqual(argv[0], 'ssh')
        self.assertEqual(argv[-2], 'elliot245@ubuntu@orb')
        self.assertIn('2222', argv)
        inner = argv[-1]
        self.assertIn('cd "$HOME"/astra-1 && exec codex --model gpt-6.3-astra', inner)
        self.assertIn('model_reasoning_effort="xhigh"', inner)
        # Codex receives its system prompt inline, never via a local file path.
        self.assertIn('You are a remote worker.', inner)
        self.assertNotIn(tmpdir, inner)


if __name__ == '__main__':
    unittest.main()
