from __future__ import annotations

import argparse
import io
import json
import os
import shutil
import subprocess
import sys
import tempfile
import unittest
from contextlib import redirect_stdout
from pathlib import Path
from unittest.mock import patch

SCRIPTS_DIR = Path(__file__).resolve().parents[1]
if str(SCRIPTS_DIR) not in sys.path:
    sys.path.insert(0, str(SCRIPTS_DIR))

import main  # noqa: E402
from commands.preflight import cmd_preflight, run_in_tmux, tool_limits  # noqa: E402

SECRET = 'person@example.com sk-secret-token'


class PreflightTests(unittest.TestCase):
    def setUp(self):
        self.home = Path(tempfile.mkdtemp(prefix='agent-manager-preflight-test-'))
        self.addCleanup(shutil.rmtree, self.home, ignore_errors=True)
        self.config = {
            'file_id': 'main',
            'launcher': 'codex',
            'launcher_args': [],
            'working_directory': str(self.home),
        }
        self.commands: list[str] = []

    def report(self, answers, tmux=True, **options):
        """answers: {part of the command: (exit code or None, output)}"""

        def runner(command, timeout):
            self.commands.append(command)
            for part, answer in answers.items():
                if part in command:
                    return answer
            raise AssertionError(f'unexpected command: {command}')

        args = argparse.Namespace(agent='main', json=True, only=None, model_trial=False, timeout=5)
        vars(args).update(options)
        out = io.StringIO()
        with patch.object(main, 'resolve_agent', return_value=self.config), patch.object(
            main, 'check_tmux', return_value=tmux
        ), patch.object(main, 'resolve_launcher_command', side_effect=lambda name: name), redirect_stdout(out):
            code = cmd_preflight(args, deps=main, runner=runner)
        value = json.loads(out.getvalue())
        value['exit'] = code
        value['codes'] = {c['id']: c['code'] for c in value['checks']}
        value['statuses'] = {c['id']: c['status'] for c in value['checks']}
        return value

    OK = {'--version': (0, 'codex-cli 0.98.0'), 'login status': (0, f'Logged in as {SECRET}')}

    def test_ready_agent_uses_the_start_command(self):
        self.config['env_file'] = str(self.home / 'env')
        r = self.report(self.OK)
        self.assertEqual(r['codes'], {'runtime': 'ok', 'workspace': 'ok', 'tool': 'ok', 'login': 'ok'})
        self.assertEqual((r['exit'], r['version']), (0, '0.98.0'))
        for command in self.commands:
            self.assertIn(f'cd {self.home}', command)
            self.assertIn(str(self.home / 'env'), command)
            self.assertIn('$HOME/.local/bin', command)

    def test_failures_stay_apart(self):
        cases = [
            ({'--version': (127, 'sh: codex: not found')}, 'tool', 'not_installed'),
            ({'--version': (None, '')}, 'tool', 'timeout'),
            ({'--version': (1, 'boom')}, 'tool', 'failed'),
            ({'login status': (1, 'Not logged in')}, 'login', 'signed_out'),
            ({'login status': (None, '')}, 'login', 'timeout'),
            ({'login status': (2, "error: unrecognized subcommand 'status'")}, 'login', 'unknown'),
        ]
        for change, check, code in cases:
            with self.subTest(code=code, check=check):
                r = self.report({**self.OK, **change})
                self.assertEqual(r['codes'][check], code)
                self.assertEqual(r['statuses'][check], 'unknown' if code == 'unknown' else 'failed')

    def test_what_could_not_be_tried_is_unknown_not_missing(self):
        r = self.report({}, tmux=False)
        self.assertEqual(r['codes'], {'runtime': 'tmux_missing', 'workspace': 'ok', 'tool': 'unknown', 'login': 'unknown'})
        self.config['working_directory'] = str(self.home / 'gone')
        r = self.report({})
        self.assertEqual((r['codes']['workspace'], r['codes']['tool']), ('missing', 'unknown'))
        self.config['remote'] = {'ssh': 'user@host'}
        self.assertEqual(set(self.report({})['codes'].values()), {'unknown'})
        self.assertEqual(self.commands, [])

    def test_model_is_only_tried_on_request(self):
        self.config['launcher_args'] = ['--profile', 'work', '--model=m-1', '--dangerously-bypass-approvals-and-sandbox']
        self.assertNotIn('model', self.report(self.OK)['codes'])
        for answer, code in [
            ((0, 'OK'), 'ok'),
            ((1, "The model 'm-1' does not exist"), 'unavailable'),
            ((1, '401 Unauthorized'), 'signed_out'),
            ((1, 'You have hit your usage limit'), 'quota'),
            ((None, ''), 'timeout'),
        ]:
            r = self.report({**self.OK, ' exec ': answer}, model_trial=True)
            self.assertEqual(r['codes']['model'], code)
        trial = self.commands[-1]
        self.assertIn('exec --sandbox read-only', trial)
        self.assertIn('--profile work --model m-1', trial)
        self.assertNotIn('bypass', trial)

    def test_claude_login_never_becomes_a_prompt(self):
        self.config['launcher'] = 'claude'
        version = {'--version': (0, '2.1.0 (Claude Code)')}
        old = self.report({**version, '--help': (0, 'Commands:\n  mcp   Configure')})
        self.assertEqual(old['codes']['login'], 'unknown')
        self.assertFalse(any('auth status' in c for c in self.commands))
        new = {**version, '--help': (0, 'Commands:\n  auth  Manage'), 'auth status': (0, '{"loggedIn": true}')}
        self.assertEqual(self.report(new)['codes']['login'], 'ok')
        new['auth status'] = (1, '{"loggedIn": false}')
        self.assertEqual(self.report(new)['codes']['login'], 'signed_out')
        trial = self.report({**new, " -p ": (0, 'OK')}, only='model', model_trial=True)
        self.assertEqual(trial['codes'], {'model': 'ok'})
        self.assertIn("--no-session-persistence", self.commands[-1])

    def test_report_keeps_output_private_and_repeats_only_what_was_asked(self):
        r = self.report(self.OK, only='login')
        self.assertEqual(list(r['codes']), ['login'])
        self.assertNotIn('person@', json.dumps(r))
        self.assertNotIn('sk-secret', json.dumps(r))
        # Another account reads differently under the same configuration.
        other = self.report({'login status': (0, 'Logged in as someone else')}, only='login')
        self.assertEqual(other['fingerprint'], r['fingerprint'])
        self.assertNotEqual(other['account'], r['account'])

    def test_fingerprint_follows_what_would_run(self):
        first = self.report(self.OK)['fingerprint']
        self.assertEqual(self.report(self.OK)['fingerprint'], first)
        seen = {first}
        for change in (
            {'launcher_args': ['--model', 'other']},
            {'launcher_config': {'model': 'other'}},
            {'launcher': '/opt/codex'},
            {'env_file': 'missing.env'},
        ):
            self.config.update(change)
            seen.add(self.report(self.OK)['fingerprint'])
        self.assertEqual(len(seen), 5)

    def test_invalid_requests(self):
        args = argparse.Namespace(agent='main', json=True, only='model', model_trial=False, timeout=5)
        with redirect_stdout(io.StringIO()):
            self.assertEqual(cmd_preflight(args, deps=main), 2)
            args.only = 'everything'
            self.assertEqual(cmd_preflight(args, deps=main), 2)

    def test_tool_limits_repeat_the_launch_flags(self):
        self.assertEqual(tool_limits('codex', ['--sandbox', 'read-only']), 'read_only')
        self.assertEqual(tool_limits('codex', ['--sandbox=workspace-write']), 'workspace_write')
        self.assertEqual(tool_limits('codex', ['--yolo', '--sandbox', 'read-only']), 'bypassed')
        self.assertEqual(tool_limits('claude', ['--dangerously-skip-permissions']), 'bypassed')
        self.assertEqual(tool_limits('claude', ['--permission-mode', 'plan']), 'read_only')
        self.assertEqual(tool_limits('codex', []), 'unknown')

    @unittest.skipUnless(shutil.which('tmux'), 'tmux is not installed')
    def test_tmux_runner_returns_codes_and_leaves_no_session(self):
        # A private tmux server, so this never touches the person's own.
        with tempfile.TemporaryDirectory(prefix='amp-') as socket_dir, patch.dict(os.environ, {'TMUX_TMPDIR': socket_dir}):
            os.environ.pop('TMUX', None)
            self.assertEqual(run_in_tmux('echo hi; exit 3', 10), (3, 'hi\n'))
            self.assertEqual(run_in_tmux('no-such-command-here', 10)[0], 127)
            self.assertEqual(run_in_tmux('sleep 30', 0.3), (None, ''))
            left = subprocess.run(['tmux', 'list-sessions'], capture_output=True, text=True).stdout
            self.assertNotIn('preflight', left)


if __name__ == '__main__':
    unittest.main()
