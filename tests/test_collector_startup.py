import base64
import io
import json
import os
from pathlib import Path
import socket
import subprocess
import sys
import tempfile
import time
import unittest
from unittest.mock import patch
from urllib.request import ProxyHandler, Request, build_opener

import setup_collector as launcher


class StartupTests(unittest.TestCase):
    def test_initialization_failure_is_logged_and_explained(self):
        with tempfile.TemporaryDirectory() as directory:
            with patch.object(launcher, 'ROOT', Path(directory)), \
                 patch.object(launcher.sys, 'platform', 'linux'), \
                 patch.object(launcher.sys, 'stderr', new_callable=io.StringIO) as stderr:
                try:
                    raise RuntimeError('fixture startup failure')
                except RuntimeError as error:
                    launcher.report_startup_error(error)
                log = Path(directory) / 'collector-startup.log'
                self.assertIn('fixture startup failure', log.read_text(encoding='utf-8'))
                self.assertIn(str(log), stderr.getvalue())
                self.assertIn('RuntimeError', stderr.getvalue())

    def test_windowless_server_logs_beside_executable(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            output = None
            try:
                with patch.object(launcher, 'ROOT', root), \
                     patch.object(launcher, 'settings_directory', side_effect=AssertionError('external log path used')), \
                     patch.object(launcher.sys, 'argv', ['collector.exe', '--run-server']), \
                     patch.object(launcher.sys, 'stdout', None), \
                     patch.object(launcher.sys, 'stderr', None), \
                     patch.object(launcher.runpy, 'run_path', side_effect=lambda *args, **kwargs: print('fixture service log', flush=True)):
                    launcher.main()
                    output = launcher.sys.stdout
                    self.assertEqual(Path(output.name), root / 'collector.log')
                self.assertIn('fixture service log', (root / 'collector.log').read_text(encoding='utf-8'))
            finally:
                if output is not None:
                    output.close()

    def test_missing_tk_explains_standalone_option(self):
        with patch.object(launcher, 'TK_IMPORT_ERROR', ImportError('fixture missing Tk')), \
             patch.object(launcher.sys, 'argv', ['setup_collector.py']):
            with self.assertRaisesRegex(RuntimeError, 'tkinter'):
                launcher.main()

    def test_direct_server_survives_ascii_console(self):
        with tempfile.TemporaryDirectory() as directory:
            with socket.socket() as candidate:
                candidate.bind(('127.0.0.1', 0))
                port = candidate.getsockname()[1]
            environment = dict(os.environ, MONITOR_TOKEN='fixture-token', MONITOR_PASSWORD='fixture-password',
                               PYTHONIOENCODING='ascii')
            server = subprocess.Popen([sys.executable, str(launcher.ROOT / 'server.py'), '--port', str(port),
                                       '--db', str(Path(directory) / 'test.sqlite3')],
                                      env=environment, stdout=subprocess.PIPE, stderr=subprocess.PIPE)
            try:
                opener = build_opener(ProxyHandler({}))
                auth = 'Basic ' + base64.b64encode(b'admin:fixture-password').decode()
                deadline = time.monotonic() + 5
                while time.monotonic() < deadline:
                    self.assertIsNone(server.poll(), 'source server exited under ASCII console encoding')
                    try:
                        with opener.open(Request(f'http://127.0.0.1:{port}/api/devices',
                                                 headers={'Authorization': auth}), timeout=1) as response:
                            self.assertEqual(json.load(response), {'devices': []})
                        self.assertIn('看板已监听', server.stdout.readline().decode('utf-8'))
                        break
                    except OSError:
                        time.sleep(0.05)
                else:
                    self.fail('source server did not become ready')
            finally:
                server.terminate()
                server.communicate(timeout=5)

    def test_server_entry_mode_authenticates_without_opening_gui(self):
        with tempfile.TemporaryDirectory() as directory:
            with socket.socket() as candidate:
                candidate.bind(('127.0.0.1', 0))
                port = candidate.getsockname()[1]
            environment = {**os.environ, 'MONITOR_TOKEN': 'fixture-startup-token',
                           'MONITOR_PASSWORD': 'fixture-startup-password'}
            server = subprocess.Popen([sys.executable, str(launcher.ROOT / 'setup_collector.py'), '--run-server',
                                       '--host', '127.0.0.1', '--port', str(port),
                                       '--db', str(Path(directory) / 'fixture.sqlite3')],
                                      env=environment, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
            opener = build_opener(ProxyHandler({}))
            auth = 'Basic ' + base64.b64encode(b'admin:fixture-startup-password').decode()
            try:
                deadline = time.monotonic() + 10
                while time.monotonic() < deadline:
                    self.assertIsNone(server.poll())
                    try:
                        request = Request(f'http://127.0.0.1:{port}/api/devices', headers={'Authorization': auth})
                        with opener.open(request, timeout=1) as response:
                            self.assertEqual(json.load(response), {'devices': []})
                        break
                    except OSError:
                        time.sleep(0.05)
                else:
                    self.fail('server entry did not become ready')
            finally:
                server.terminate()
                server.wait(timeout=5)
