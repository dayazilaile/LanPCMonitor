import base64
from contextlib import closing
import json
import os
from pathlib import Path
import secrets
import sqlite3
import subprocess
import sys
import tempfile
import time
import unittest
from unittest.mock import Mock, patch
from urllib.error import HTTPError
from urllib.request import ProxyHandler, Request, build_opener

from assistance import Assistance, validate_input, wake_packet

ROOT = Path(__file__).resolve().parents[1]


class AssistanceTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.folder = tempfile.TemporaryDirectory()
        cls.token, cls.password = secrets.token_urlsafe(24), secrets.token_urlsafe(24)
        cls.server = subprocess.Popen(
            [sys.executable, str(ROOT / "server.py"), "--port", "0", "--db", cls.folder.name + "/test.sqlite3"],
            env=dict(os.environ, MONITOR_TOKEN=cls.token, MONITOR_PASSWORD=cls.password),
            stdout=subprocess.PIPE, stderr=subprocess.DEVNULL,
        )
        line = cls.server.stdout.readline().decode("utf-8")
        cls.url = "http://127.0.0.1:" + line.rsplit(":", 1)[1].strip()
        cls.opener = build_opener(ProxyHandler({}))
        cls.viewer = "Basic " + base64.b64encode(("admin:" + cls.password).encode()).decode()

    @classmethod
    def tearDownClass(cls):
        cls.server.terminate()
        cls.server.communicate(timeout=5)
        cls.folder.cleanup()

    def request(self, path, payload=None, headers=None, viewer=False):
        authorization = self.viewer if viewer else "Bearer " + self.token
        request = Request(self.url + path, data=json.dumps(payload).encode() if payload is not None else None,
                          headers={"Authorization": authorization, **(headers or {})})
        with self.opener.open(request, timeout=3) as response:
            return json.load(response)

    def setUp(self):
        self.device = self.id().rsplit(".", 1)[-1]
        self.key = "a" * 64
        self.agent_headers = {"X-Device-Key": self.key}
        self.request("/api/report", dict(id=self.device, name="Test", os="Windows", cpu=10, memory=20, disk=30,
                                        details={"assist_enabled": True}))
        self.request("/api/assist/agent/register", {"id": self.device}, self.agent_headers)
        self.request("/api/assist/agent/poll", {"id": self.device}, self.agent_headers)
        self.csrf_headers = {"X-Monitor-CSRF": self.request("/api/assist/token", viewer=True)["csrf"]}

    def start_session(self):
        return self.request("/api/assist/start", {"id": self.device}, self.csrf_headers, viewer=True)["session"]

    def test_consent_relay_and_stop(self):
        session = self.start_session()
        poll = self.request("/api/assist/agent/poll", {"id": self.device}, self.agent_headers)
        self.assertEqual(poll["state"], "pending")
        with self.assertRaises(HTTPError) as error:
            self.request("/api/assist/input", {"session": session, "commands": [{"kind": "text", "text": "abc"}]},
                         self.csrf_headers, viewer=True)
        self.assertEqual(error.exception.code, 409)
        with self.assertRaises(HTTPError):
            self.request("/api/assist/agent/frame", {"id": self.device, "session": session,
                         "width": 1, "height": 1, "frame": "/9j/2Q=="}, self.agent_headers)
        self.request("/api/assist/agent/answer", {"id": self.device, "session": session, "accepted": True}, self.agent_headers)
        self.request("/api/assist/input", {"session": session, "commands": [
            {"kind": "mouse", "x": 0.2, "y": 0.4, "action": "left_down"},
            {"kind": "text", "text": "测试"},
        ]}, self.csrf_headers, viewer=True)
        commands = self.request("/api/assist/agent/poll", {"id": self.device}, self.agent_headers)["commands"]
        self.assertEqual(commands[1]["text"], "测试")
        self.assertEqual(self.request("/api/assist/agent/poll", {"id": self.device}, self.agent_headers)["commands"], [])
        frame = base64.b64encode(b"\xff\xd8\xff\xd9").decode()
        self.request("/api/assist/agent/frame", {"id": self.device, "session": session,
                     "width": 1, "height": 1, "frame": frame}, self.agent_headers)
        viewed = self.request("/api/assist/view?session=" + session, viewer=True)
        self.assertEqual(viewed["state"], "active")
        self.assertEqual(viewed["frame"], frame)
        self.request("/api/assist/stop", {"session": session}, self.csrf_headers, viewer=True)
        with self.assertRaises(HTTPError):
            self.request("/api/assist/view?session=" + session, viewer=True)
        self.assertEqual(self.request("/api/assist/agent/poll", {"id": self.device}, self.agent_headers)["state"], "idle")

    def test_start_requires_recent_authenticated_poll(self):
        device = self.device + "-waiting"
        self.request("/api/report", dict(id=device, name="Waiting", os="Windows", cpu=0, memory=0, disk=0,
                                        details={"assist_enabled": True}))
        self.request("/api/assist/agent/register", {"id": device}, self.agent_headers)
        with self.assertRaises(HTTPError) as error:
            self.request("/api/assist/start", {"id": device}, self.csrf_headers, viewer=True)
        self.assertEqual(error.exception.code, 409)
        self.request("/api/assist/agent/poll", {"id": device}, self.agent_headers)
        found = next(item for item in self.request("/api/devices", viewer=True)["devices"] if item["id"] == device)
        self.assertTrue(found["assist_connected"])
        self.assertIn("session", self.request("/api/assist/start", {"id": device}, self.csrf_headers, viewer=True))

    def test_pairing_and_csrf_protection(self):
        with self.assertRaises(HTTPError) as error:
            self.request("/api/assist/start", {"id": self.device}, viewer=True)
        self.assertEqual(error.exception.code, 403)
        with self.assertRaises(HTTPError) as error:
            self.request("/api/assist/agent/register", {"id": self.device}, {"X-Device-Key": "b" * 64})
        self.assertEqual(error.exception.code, 409)
        with self.assertRaises(HTTPError) as error:
            self.request("/api/assist/agent/poll", {"id": self.device}, {"X-Device-Key": "b" * 64})
        self.assertEqual(error.exception.code, 403)

    def test_history_ranges_and_old_backlog(self):
        now = time.time()
        base = dict(id=self.device, name="Test", os="Windows", cpu=50, memory=20, disk=30)
        current = dict(base, sample_id="current", sampled_at=now, details={
            "cpu_model": "Current CPU", "disk_active": 40, "disk_read_rate": 1000,
            "networks": [{"name": "LAN", "mac": "", "ipv4": ["192.168.1.2"], "receive_rate": 2000, "send_rate": 1000}],
        })
        self.request("/api/reports", [current])
        self.request("/api/reports", [dict(base, sample_id="older", sampled_at=now - 60, details={"cpu_model": "Old CPU"})])
        device = next(item for item in self.request("/api/devices", viewer=True)["devices"] if item["id"] == self.device)
        self.assertEqual(device["details"]["cpu_model"], "Current CPU")
        history = self.request("/api/history?id=" + self.device + "&minutes=10", viewer=True)["samples"]
        self.assertEqual(history[-1]["details"]["network_receive_rate"], 2000)
        self.assertEqual(history[-1]["details"]["disk_active"], 40)
        self.assertNotIn("cpu_model", history[-1]["details"])
        with self.assertRaises(HTTPError):
            self.request("/api/history?id=" + self.device + "&minutes=invalid", viewer=True)


class SessionExpiryTests(unittest.TestCase):
    def test_disconnected_agent_expires_even_with_viewer_heartbeat(self):
        with tempfile.TemporaryDirectory() as folder:
            manager = Assistance(Path(folder) / "test.sqlite3")
            now = time.monotonic()
            manager.sessions["session"] = dict(state="active", created=now, deadline=now + 30, agent_seen=now - 16)
            manager.cleanup()
            self.assertEqual(manager.sessions, {})

    def test_remote_switch_blocks_requests_and_wake_validates_target(self):
        with tempfile.TemporaryDirectory() as folder:
            database = Path(folder) / "test.sqlite3"
            manager = Assistance(database, enabled=False)
            handler = Mock()
            manager.post(handler, "/api/assist/agent/poll")
            handler.send_json.assert_called_once_with(403, {"error": "主控端已关闭远程功能"})

            manager.enabled = True
            handler.server.offline_after = 45
            mac = "02:11:22:33:44:55"
            with closing(sqlite3.connect(database)) as db, db:
                db.execute("CREATE TABLE devices (id TEXT, report TEXT, seen REAL)")
                db.execute("INSERT INTO devices VALUES (?, ?, ?)", (
                    "pc", json.dumps({"details": {"wake_enabled": True, "networks": [{"mac": mac}]}}),
                    time.time() - 60,
                ))
            handler.send_json.reset_mock()
            with patch("assistance.socket.socket") as socket_factory:
                manager.wake(handler, {"id": "pc", "mac": "22:11:22:33:44:55"})
                self.assertEqual(handler.send_json.call_args.args[0], 409)
                socket_factory.assert_not_called()
                manager.wake(handler, {"id": "pc", "mac": mac})
                sender = socket_factory.return_value.__enter__.return_value
                sender.sendto.assert_called_once_with(bytes([255]) * 6 + bytes.fromhex("021122334455") * 16,
                                                      ("255.255.255.255", 9))
                handler.send_json.assert_called_with(200, {"ok": True})
                manager.wake(handler, {"id": "pc", "mac": mac})
                self.assertEqual(handler.send_json.call_args.args[0], 429)
        with self.assertRaises(ValueError):
            wake_packet("ff:ff:ff:ff:ff:ff")

    def test_input_validation(self):
        for command in [
            {"kind": "mouse", "x": float("nan"), "y": 0, "action": "move"},
            {"kind": "key", "key": True, "down": True},
            {"kind": "shell", "text": "invalid"},
            {"kind": "text", "text": "x" * 513},
        ]:
            with self.assertRaises(ValueError):
                validate_input(command)
