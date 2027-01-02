from __future__ import annotations
import subprocess
import sys
import unittest
from pathlib import Path
from unittest.mock import patch


SCRIPTS_DIR = Path(__file__).resolve().parents[1]
if str(SCRIPTS_DIR) not in sys.path:
    sys.path.insert(0, str(SCRIPTS_DIR))

import tmux_helper  # noqa: E402


class SendKeysTests(unittest.TestCase):
    @patch('tmux_helper._agent_pane_target', return_value='%1')
    @patch('tmux_helper.session_exists', return_value=True)
    @patch('tmux_helper.time.sleep', return_value=None)
    @patch('tmux_helper.subprocess.run')
    def test_multiline_paste_preserves_native_submit_boundaries(
        self, mock_run, _mock_sleep, _mock_session_exists, _mock_target,
    ):
        message = '# Task Assignment\n\n中文入站消息\n' + 'context\n' * 32
        for native_enter in (True, False):
            for send_enter in (True, False):
                with self.subTest(native_enter=native_enter, send_enter=send_enter):
                    commands = []
                    captures = iter(['composer\n', 'submitted\n'])
                    payloads = []

                    def fake_run(arguments, *positional, **kwargs):
                        commands.append(arguments)
                        if arguments[:3] == ['tmux', 'load-buffer', '-b'] and arguments[3].startswith('agent-send-'):
                            payloads.append(Path(arguments[-1]).read_text())
                        if arguments[:2] == ['tmux', 'capture-pane']:
                            return subprocess.CompletedProcess(arguments, 0, stdout=next(captures))
                        return subprocess.CompletedProcess(arguments, 0, stdout='')

                    mock_run.side_effect = fake_run
                    result = tmux_helper.send_keys(
                        'main', message, send_enter=send_enter, enter_via_key=native_enter,
                    )

                    self.assertTrue(result)
                    self.assertEqual(payloads, [message])
                    paste = next(
                        command for command in commands
                        if command[:4] == ['tmux', 'paste-buffer', '-d', '-b'] and command[4].startswith('agent-send-')
                    )
                    load = next(command for command in commands if command[1] == 'load-buffer')
                    self.assertEqual(load[3], paste[4])
                    self.assertEqual('-p' in paste, native_enter)
                    enter_keys = [
                        command for command in commands
                        if command[:2] == ['tmux', 'send-keys']
                        and command[-1] in ('C-m', 'Enter')
                    ]
                    self.assertEqual(len(enter_keys), int(native_enter and send_enter))
                    newline_pastes = [
                        command for command in commands
                        if command[:5] == ['tmux', 'paste-buffer', '-d', '-b', 'enter-key']
                    ]
                    self.assertEqual(len(newline_pastes), int(not native_enter and send_enter))
                    if enter_keys:
                        self.assertLess(commands.index(paste), commands.index(enter_keys[0]))

    @patch('tmux_helper._agent_pane_target', return_value='%1')
    @patch('tmux_helper.session_exists', return_value=True)
    @patch('tmux_helper.time.sleep', return_value=None)
    @patch('tmux_helper.subprocess.run')
    def test_enter_via_key_uses_native_enter_first(self, mock_run, _mock_sleep, _mock_session_exists, _mock_target):
        commands = []
        capture_index = {'count': 0}

        def fake_run(args, *pargs, **kwargs):
            commands.append(args)
            if args[:5] == ['tmux', 'capture-pane', '-p', '-t', '%1']:
                capture_index['count'] += 1
                stdout = 'before\n' if capture_index['count'] == 1 else 'after\n'
                return subprocess.CompletedProcess(args=args, returncode=0, stdout=stdout)
            return subprocess.CompletedProcess(args=args, returncode=0, stdout='')

        mock_run.side_effect = fake_run

        ok = tmux_helper.send_keys(
            'emp-0001',
            'hello from test',
            send_enter=True,
            enter_via_key=True,
        )

        self.assertTrue(ok)
        self.assertTrue(any(cmd[:4] == ['tmux', 'send-keys', '-t', '%1'] and cmd[-1] == 'C-m' for cmd in commands))
        self.assertFalse(any(cmd[:4] == ['tmux', 'load-buffer', '-b', 'enter-key'] for cmd in commands))

    @patch('tmux_helper._agent_pane_target', return_value='%1')
    @patch('tmux_helper.session_exists', return_value=True)
    @patch('tmux_helper.time.sleep', return_value=None)
    @patch('tmux_helper.subprocess.run')
    def test_enter_via_key_returns_false_when_native_and_fallback_do_not_change_pane(
        self,
        mock_run,
        _mock_sleep,
        _mock_session_exists,
        _mock_target,
    ):
        commands = []

        def fake_run(args, *pargs, **kwargs):
            commands.append(args)
            if args[:5] == ['tmux', 'capture-pane', '-p', '-t', '%1']:
                return subprocess.CompletedProcess(args=args, returncode=0, stdout='unchanged\n')
            return subprocess.CompletedProcess(args=args, returncode=0, stdout='')

        mock_run.side_effect = fake_run

        ok = tmux_helper.send_keys(
            'emp-0001',
            'hello from test',
            send_enter=True,
            enter_via_key=True,
        )

        self.assertFalse(ok)
        # Native Enter is retried; a newline paste must NOT be used as a fallback
        # for native-Enter TUIs (Cursor/Codex/Grok) — it only inserts a paste chip and
        # cannot submit the turn.
        c_m_count = sum(1 for cmd in commands if cmd[:4] == ['tmux', 'send-keys', '-t', '%1'] and cmd[-1] == 'C-m')
        self.assertEqual(c_m_count, 2)
        self.assertFalse(any(cmd[:4] == ['tmux', 'load-buffer', '-b', 'enter-key'] for cmd in commands))
        self.assertFalse(any(cmd[:5] == ['tmux', 'paste-buffer', '-d', '-b', 'enter-key'] for cmd in commands))

    @patch('tmux_helper._agent_pane_target', return_value='%1')
    @patch('tmux_helper.session_exists', return_value=True)
    @patch('tmux_helper.time.sleep', return_value=None)
    @patch('tmux_helper.subprocess.run')
    def test_enter_via_key_retries_native_enter_when_submit_is_slow(
        self,
        mock_run,
        _mock_sleep,
        _mock_session_exists,
        _mock_target,
    ):
        commands = []
        captures = iter(
            ['unchanged\n']  # attempt-1 before
            + ['unchanged\n'] * 10  # attempt-1 probes (2s window)
            + ['unchanged\n']  # attempt-2 before
            + ['submitted\n']  # attempt-2 probe-1
        )

        def fake_run(args, *pargs, **kwargs):
            commands.append(args)
            if args[:5] == ['tmux', 'capture-pane', '-p', '-t', '%1']:
                return subprocess.CompletedProcess(args=args, returncode=0, stdout=next(captures))
            return subprocess.CompletedProcess(args=args, returncode=0, stdout='')

        mock_run.side_effect = fake_run

        ok = tmux_helper.send_keys(
            'emp-0001',
            'hello from test',
            send_enter=True,
            enter_via_key=True,
        )

        self.assertTrue(ok)
        c_m_count = sum(1 for cmd in commands if cmd[:4] == ['tmux', 'send-keys', '-t', '%1'] and cmd[-1] == 'C-m')
        self.assertEqual(c_m_count, 2)
        self.assertFalse(any(cmd[:4] == ['tmux', 'load-buffer', '-b', 'enter-key'] for cmd in commands))

    @patch('tmux_helper._agent_pane_target', return_value='%1')
    @patch('tmux_helper.session_exists', return_value=True)
    @patch('tmux_helper.time.sleep', return_value=None)
    @patch('tmux_helper.subprocess.run')
    def test_enter_without_native_key_falls_back_to_newline_paste(
        self,
        mock_run,
        _mock_sleep,
        _mock_session_exists,
        _mock_target,
    ):
        commands = []
        capture_outputs = iter([
            'unchanged\n',  # fallback before
            'changed\n',    # fallback probe-1
        ])

        def fake_run(args, *pargs, **kwargs):
            commands.append(args)
            if args[:5] == ['tmux', 'capture-pane', '-p', '-t', '%1']:
                return subprocess.CompletedProcess(args=args, returncode=0, stdout=next(capture_outputs))
            return subprocess.CompletedProcess(args=args, returncode=0, stdout='')

        mock_run.side_effect = fake_run

        ok = tmux_helper.send_keys(
            'emp-0001',
            'hello from test',
            send_enter=True,
            enter_via_key=False,
        )

        self.assertTrue(ok)
        self.assertFalse(any(cmd[:4] == ['tmux', 'send-keys', '-t', '%1'] and cmd[-1] == 'C-m' for cmd in commands))
        self.assertTrue(any(cmd[:4] == ['tmux', 'load-buffer', '-b', 'enter-key'] for cmd in commands))
        self.assertTrue(any(cmd[:5] == ['tmux', 'paste-buffer', '-d', '-b', 'enter-key'] for cmd in commands))


class InterruptAgentTests(unittest.TestCase):
    def test_interrupt_key_for_launcher(self):
        self.assertEqual(tmux_helper.interrupt_key_for_launcher('/home/test/.local/bin/grok'), 'Escape')
        self.assertEqual(tmux_helper.interrupt_key_for_launcher('grok'), 'Escape')
        self.assertEqual(
            tmux_helper.interrupt_key_for_launcher('/home/test/.cursor/bin/cursor-agent'),
            'C-c',
        )
        self.assertEqual(tmux_helper.interrupt_key_for_launcher('codex'), 'C-c')

    @patch('tmux_helper.time.sleep', return_value=None)
    @patch('tmux_helper._tmux_send_key', return_value=True)
    def test_interrupt_agent_sends_escape_for_grok(self, mock_send_key, mock_sleep):
        ok = tmux_helper.interrupt_agent('main', launcher='/home/test/.local/bin/grok')
        self.assertTrue(ok)
        mock_send_key.assert_called_once_with('main', 'Escape')
        mock_sleep.assert_called_once_with(0.5)

    @patch('tmux_helper.time.sleep', return_value=None)
    @patch('tmux_helper._tmux_send_key', return_value=True)
    def test_interrupt_agent_sends_ctrl_c_for_cursor(self, mock_send_key, mock_sleep):
        ok = tmux_helper.interrupt_agent('main', launcher='/home/test/.cursor/bin/cursor-agent')
        self.assertTrue(ok)
        mock_send_key.assert_called_once_with('main', 'C-c')
        mock_sleep.assert_called_once_with(0.25)


class ComposerSubmitTests(unittest.TestCase):
    """Native-Enter submits are only confirmed once the composer is empty."""

    @patch('tmux_helper._agent_pane_target', return_value='%1')
    @patch('tmux_helper.session_exists', return_value=True)
    @patch('tmux_helper.time.sleep', return_value=None)
    @patch('tmux_helper.subprocess.run')
    def test_late_echo_of_draft_is_not_mistaken_for_submit(
        self, mock_run, _mock_sleep, _mock_session_exists, _mock_target,
    ):
        empty = '› Ask Codex to do anything\n  gpt · ~/w\n'
        draft = '› Smoke test: reply with pong\n  gpt · ~/w\n'
        submitted = '› Smoke test: reply with pong\n• pong\n› Ask Codex to do anything\n  gpt · ~/w\n'
        captures = iter(
            [empty]            # attempt-1 before: the typed text has not echoed yet
            + [draft] * 10     # echo arrives, Enter was swallowed: still a draft
            + [draft]          # attempt-2 before
            + [submitted]      # attempt-2 probe: composer is empty again
        )
        commands = []

        def fake_run(args, *pargs, **kwargs):
            commands.append(args)
            if args[:2] == ['tmux', 'capture-pane']:
                return subprocess.CompletedProcess(args, 0, stdout=next(captures))
            return subprocess.CompletedProcess(args, 0, stdout='')

        mock_run.side_effect = fake_run
        ok = tmux_helper.send_keys(
            'emp-0001', 'Smoke test: reply with pong', send_enter=True,
            clear_input=True, escape_first=True, enter_via_key=True,
        )
        self.assertTrue(ok)
        enters = [c for c in commands if c[:2] == ['tmux', 'send-keys'] and c[-1] == 'C-m']
        self.assertEqual(len(enters), 2)

    @patch('tmux_helper._agent_pane_target', return_value='%1')
    @patch('tmux_helper.session_exists', return_value=True)
    @patch('tmux_helper.time.sleep', return_value=None)
    @patch('tmux_helper.subprocess.run')
    def test_draft_left_in_composer_reports_failure(
        self, mock_run, _mock_sleep, _mock_session_exists, _mock_target,
    ):
        draft = '› hello there\n'

        def fake_run(args, *pargs, **kwargs):
            if args[:2] == ['tmux', 'capture-pane']:
                return subprocess.CompletedProcess(args, 0, stdout=draft)
            return subprocess.CompletedProcess(args, 0, stdout='')

        mock_run.side_effect = fake_run
        self.assertFalse(tmux_helper.send_keys('emp-0001', 'hello there', enter_via_key=True))

    def test_composer_detection(self):
        self.assertIsNone(tmux_helper._composer_holds_draft('no prompt here', 'hello'))
        self.assertIsNone(tmux_helper._composer_holds_draft('› hello', ''))
        self.assertTrue(tmux_helper._composer_holds_draft('› [Pasted Content 1204 chars]', 'Task'))
        self.assertFalse(tmux_helper._composer_holds_draft('› hello\n• hi\n› Ask Codex', 'hello'))


if __name__ == '__main__':
    unittest.main()
