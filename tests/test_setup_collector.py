import base64
import json
from pathlib import Path
import socket
import sys
import tempfile
import time
import tkinter as tk
import unittest
from unittest.mock import patch
from urllib.request import ProxyHandler, Request, build_opener

import setup_collector as launcher


def fixture_crypto(data, decrypt=False):
    # Deterministic test substitute. Production configuration always uses Windows DPAPI.
    if decrypt:
        if not data.startswith(b'TEST:'):
            raise ValueError('fixture data invalid')
        return data[5:][::-1]
    return b'TEST:' + data[::-1]


class SettingsTests(unittest.TestCase):
    def test_validation_and_unicode_password(self):
        settings = launcher.validate_settings('fixture-ascii-token', '中文看板密码', '3000')
        self.assertEqual(settings['port'], 3000)
        for token, password, port in [('', 'pass', 3000), ('中文', 'pass', 3000),
                                      ('line\nbreak', 'pass', 3000), ('token', '', 3000),
                                      ('token', 'pass', 'invalid'), ('token', 'pass', 0),
                                      ('token', 'pass', 65536)]:
            with self.assertRaises(ValueError):
                launcher.validate_settings(token, password, port)

    def test_configuration_round_trip_and_failed_write(self):
        settings = launcher.validate_settings('fixture-token', 'fixture-password', 3050)
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / 'collector-settings.json'
            with patch.object(launcher, 'crypt_bytes', side_effect=fixture_crypto):
                launcher.save_settings(path, settings)
                self.assertEqual(launcher.load_settings(path), settings)
            saved = path.read_bytes()
            self.assertNotIn(b'fixture-token', saved)
            self.assertNotIn(b'fixture-password', saved)
            with patch.object(launcher, 'crypt_bytes', side_effect=OSError('fixture encryption failure')):
                with self.assertRaises(OSError):
                    launcher.save_settings(path, settings)
            self.assertEqual(path.read_bytes(), saved)
            self.assertEqual(list(Path(directory).glob('.collector-*')), [])

    @unittest.skipUnless(sys.platform == 'win32', 'DPAPI requires Windows')
    def test_windows_dpapi_round_trip(self):
        data = 'fixture-token-and-密码'.encode()
        encrypted = launcher.crypt_bytes(data)
        self.assertNotIn(data, encrypted)
        self.assertEqual(launcher.crypt_bytes(encrypted, decrypt=True), data)


class WindowFlowTests(unittest.TestCase):
    def setUp(self):
        try:
            self.root = tk.Tk()
        except tk.TclError:
            self.skipTest('GUI flow tests require a desktop or Xvfb')
        self.root.withdraw()
        self.directory = tempfile.TemporaryDirectory()
        self.project = Path(self.directory.name)
        for name in ['server.py', 'dashboard.html', 'dashboard.js', 'assistance.js', 'device_details.py', 'assistance.py']:
            (self.project / name).write_bytes((launcher.ROOT / name).read_bytes())
        self.crypto = patch.object(launcher, 'crypt_bytes', side_effect=fixture_crypto)
        self.crypto.start()
        self.browser = patch.object(launcher.webbrowser, 'open')
        self.open_browser = self.browser.start()
        self.dialog = patch.object(launcher.messagebox, 'showerror')
        self.show_error = self.dialog.start()
        self.config = self.project / 'settings' / 'collector-settings.json'
        self.app = launcher.CollectorWindow(self.root, project_dir=self.project, config_path=self.config)

    def wait_until(self, condition, timeout=10):
        deadline = time.monotonic() + timeout
        while not condition() and time.monotonic() < deadline:
            self.root.update()
            time.sleep(0.02)
        self.assertTrue(condition())

    def tearDown(self):
        if self.app.process is not None:
            self.app.stop()
            self.wait_until(lambda: self.app.process is None)
        self.root.destroy()
        self.dialog.stop()
        self.browser.stop()
        self.crypto.stop()
        self.directory.cleanup()

    def test_save_start_authenticate_stop_and_reload(self):
        with socket.socket() as candidate:
            candidate.bind(('127.0.0.1', 0))
            port = candidate.getsockname()[1]
        self.app.token.set('fixture-monitor-token')
        self.app.password.set('fixture-monitor-password')
        self.app.port_text.set(str(port))
        self.app.start_button.invoke()
        self.wait_until(lambda: self.app.ready)
        self.open_browser.assert_called_once_with(f'http://127.0.0.1:{port}')
        self.assertEqual(self.show_error.call_count, 0)
        self.assertTrue(self.config.exists())
        self.assertEqual(self.app.log_path, self.project / "collector.log")
        self.assertFalse((self.config.parent / "collector.log").exists())
        self.assertTrue((self.project / 'devices.sqlite3').exists())
        opener = build_opener(ProxyHandler({}))
        request = Request(f'http://127.0.0.1:{port}/api/devices', headers={
            'Authorization': 'Basic ' + base64.b64encode(b'admin:fixture-monitor-password').decode()})
        with opener.open(request, timeout=2) as response:
            self.assertEqual(json.load(response), {'devices': []})
        report = {'id': 'fixture-pc', 'name': 'Fixture computer', 'os': 'Windows',
                  'cpu': 10, 'memory': 20, 'disk': 30}
        request = Request(f'http://127.0.0.1:{port}/api/report', data=json.dumps(report).encode(),
                          headers={'Authorization': 'Bearer fixture-monitor-token', 'Content-Type': 'application/json'})
        with opener.open(request, timeout=2) as response:
            self.assertEqual(json.load(response), {'ok': True})
        self.app.stop_button.invoke()
        self.wait_until(lambda: self.app.process is None)
        self.assertTrue(self.config.exists())
        self.assertEqual(launcher.load_settings(self.config)['port'], port)
        self.assertEqual(launcher.load_settings(self.config)['token'], 'fixture-monitor-token')
        self.assertNotIn('fixture-monitor-password', self.app.log_path.read_text(encoding='utf-8'))
        self.assertNotIn('fixture-monitor-token', self.app.log_path.read_text(encoding='utf-8'))
        for widget in self.root.winfo_children():
            widget.destroy()
        self.app = launcher.CollectorWindow(self.root, project_dir=self.project, config_path=self.config)
        self.assertEqual(self.app.token.get(), 'fixture-monitor-token')
        self.assertEqual(self.app.password.get(), 'fixture-monitor-password')
        self.assertEqual(self.app.port_text.get(), str(port))
        self.app.start_button.invoke()
        self.wait_until(lambda: self.app.ready)
        self.assertEqual(self.open_browser.call_count, 2)
        self.app.stop_button.invoke()
        self.wait_until(lambda: self.app.process is None)

    def test_occupied_port_reports_failure_and_allows_retry(self):
        with socket.socket() as occupied:
            occupied.bind(('127.0.0.1', 0))
            occupied.listen()
            self.app.token.set('fixture-monitor-token')
            self.app.password.set('fixture-monitor-password')
            self.app.port_text.set(str(occupied.getsockname()[1]))
            self.app.start_button.invoke()
            self.assertIsNotNone(self.app.process)
            self.wait_until(lambda: self.app.process is None)
            self.show_error.assert_called_once()
            self.assertEqual(str(self.app.start_button['state']), 'normal')
            self.assertFalse(self.app.ready)

    def test_invalid_form_keeps_server_stopped(self):
        self.app.start_button.invoke()
        self.assertIsNone(self.app.process)
        self.assertFalse(self.config.exists())
        self.show_error.assert_called_once()


if __name__ == '__main__':
    unittest.main()
