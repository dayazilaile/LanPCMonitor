"""Authenticated, consent-based desktop assistance relayed through the collector."""
import base64
from contextlib import closing
import hashlib
import json
import secrets
import sqlite3
import socket
import re
import threading
import time


class Assistance:
    def __init__(self, database, enabled=True):
        self.database = database
        self.enabled = enabled
        self.heartbeats = {}
        self.last_wake = 0
        self.csrf = secrets.token_urlsafe(32)
        self.lock = threading.Lock()
        self.sessions = {}
        with closing(sqlite3.connect(database)) as db, db:
            db.execute("CREATE TABLE IF NOT EXISTS assist_agents (id TEXT PRIMARY KEY, key_hash TEXT NOT NULL)")

    def body(self, handler):
        size = int(handler.headers.get("Content-Length", "0"))
        if not 0 < size <= 2097152:
            raise ValueError("请求大小无效")
        handler.connection.settimeout(10)
        body = json.loads(handler.rfile.read(size))
        if not isinstance(body, dict):
            raise ValueError("请求格式无效")
        return body

    def cleanup(self):
        now = time.monotonic()
        for device_id, received in list(self.heartbeats.items()):
            if now - received > 20:
                del self.heartbeats[device_id]
        for session_id, session in list(self.sessions.items()):
            if session["deadline"] < now or now - session["created"] > 1800 or (session["state"] == "pending" and now-session["created"] > 60) or (session["state"] == "active" and now - session["agent_seen"] > 15):
                del self.sessions[session_id]

    def agent_authenticated(self, handler, device_id):
        key = handler.headers.get("X-Device-Key", "")
        if not isinstance(device_id, str) or not key or len(key) > 128:
            return False
        with closing(sqlite3.connect(self.database)) as db:
            found = db.execute("SELECT key_hash FROM assist_agents WHERE id=?", (device_id,)).fetchone()
        return bool(found and secrets.compare_digest(found[0], hashlib.sha256(key.encode()).hexdigest()))

    def devices_status(self):
        with self.lock:
            self.cleanup()
            return set(self.heartbeats)

    def wake(self, handler, body):
        device_id, mac = body.get("id"), body.get("mac")
        if not isinstance(device_id, str) or not isinstance(mac, str):
            raise ValueError("设备无效")
        packet = wake_packet(mac)
        with closing(sqlite3.connect(self.database)) as db:
            device = db.execute("SELECT report, seen FROM devices WHERE id=?", (device_id,)).fetchone()
        if not device or time.time() - device[1] < handler.server.offline_after:
            handler.send_json(409, {"error": "只能唤醒已登记的离线电脑"})
            return
        details = json.loads(device[0]).get("details", {})
        if not details.get("wake_enabled") or mac not in [nic.get("mac") for nic in details.get("networks", [])]:
            handler.send_json(409, {"error": "请选择这台电脑此前上报的网卡"})
            return
        with self.lock:
            now = time.monotonic()
            if now - self.last_wake < 3:
                handler.send_json(429, {"error": "请稍后再发送唤醒请求"})
                return
            self.last_wake = now
        try:
            with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as sender:
                sender.setsockopt(socket.SOL_SOCKET, socket.SO_BROADCAST, 1)
                sender.sendto(packet, ("255.255.255.255", 9))
        except OSError:
            handler.send_json(503, {"error": "收集端无法向局域网发送唤醒包"})
            return
        handler.send_json(200, {"ok": True})

    def viewer_get(self, handler, path, query):
        if path == "/api/assist/token":
            handler.send_json(200, {"csrf": self.csrf, "enabled": self.enabled})
            return True
        if path != "/api/assist/view":
            return False
        session_id = query.get("session", [""])[0]
        with self.lock:
            self.cleanup()
            session = self.sessions.get(session_id)
            if session is None:
                handler.send_json(404, {"error": "会话已结束"})
                return True
            session["deadline"] = time.monotonic() + (60 if session["state"] == "pending" else 30)
            result = {key: session[key] for key in ("state", "frame", "width", "height")}
        handler.send_json(200, result)
        return True

    def viewer_post(self, handler, path):
        if not handler.authorized(handler.server.viewer_auth):
            handler.send_json(401, {"error": "需要登录"})
            return
        if not secrets.compare_digest(handler.headers.get("X-Monitor-CSRF", ""), self.csrf):
            handler.send_json(403, {"error": "请刷新看板后重试"})
            return
        body = self.body(handler)
        if path == "/api/assist/wake":
            self.wake(handler, body)
            return
        with self.lock:
            self.cleanup()
            if path == "/api/assist/start":
                device_id = body.get("id")
                if not isinstance(device_id, str) or not 0 < len(device_id) <= 128:
                    raise ValueError("设备无效")
                with closing(sqlite3.connect(self.database)) as db:
                    device = db.execute("SELECT report,seen FROM devices WHERE id=?", (device_id,)).fetchone()
                    paired = db.execute("SELECT id FROM assist_agents WHERE id=?", (device_id,)).fetchone()
                if not device or time.time() - device[1] >= handler.server.offline_after:
                    handler.send_json(409, {"error": "设备离线，请先运行采集端"})
                    return
                if not paired or not json.loads(device[0]).get("details", {}).get("assist_enabled"):
                    handler.send_json(409, {"error": "请在该电脑的采集端设置中启用网页远程协助"})
                    return
                if device_id not in self.heartbeats:
                    handler.send_json(409, {"error": "采集端尚未连接网页协助通道，请检查地址、端口和配置"})
                    return
                if any(s["id"] == device_id and s["state"] in ("pending", "active") for s in self.sessions.values()):
                    handler.send_json(409, {"error": "该设备已有远程协助会话"})
                    return
                if len(self.sessions) >= 64:
                    handler.send_json(429, {"error": "会话数量已达上限，请稍后再试"})
                    return
                session_id = secrets.token_urlsafe(32)
                now = time.monotonic()
                self.sessions[session_id] = dict(
                    id=device_id, state="pending", created=now, deadline=now + 60, agent_seen=now,
                    frame="", width=0, height=0, commands=[],
                )
                handler.send_json(200, {"session": session_id})
                return
            session_id = body.get("session")
            session = self.sessions.get(session_id) if isinstance(session_id, str) else None
            if not session:
                handler.send_json(404, {"error": "会话已结束"})
                return
            if path == "/api/assist/stop":
                del self.sessions[session_id]
            elif path == "/api/assist/input":
                if session["state"] != "active":
                    handler.send_json(409, {"error": "正在等待被控电脑确认"})
                    return
                commands = body.get("commands")
                if not isinstance(commands, list) or not 0 < len(commands) <= 32:
                    raise ValueError("输入数量无效")
                validated = [validate_input(command) for command in commands]
                if len(session["commands"]) + len(validated) > 128:
                    handler.send_json(429, {"error": "输入队列繁忙，请稍后再试"})
                    return
                session["commands"].extend(validated)
                session["deadline"] = time.monotonic() + 30
            else:
                handler.send_json(404, {"error": "找不到接口"})
                return
        handler.send_json(200, {"ok": True})

    def agent_post(self, handler, path):
        if not handler.authorized(handler.server.agent_auth):
            handler.send_json(401, {"error": "上报令牌无效"})
            return
        body = self.body(handler)
        device_id = body.get("id")
        key = handler.headers.get("X-Device-Key", "")
        if not isinstance(device_id, str) or not 0 < len(device_id) <= 128 or not 32 <= len(key) <= 128:
            raise ValueError("设备凭据无效")
        if path == "/api/assist/agent/register":
            digest = hashlib.sha256(key.encode()).hexdigest()
            with closing(sqlite3.connect(self.database)) as db, db:
                db.execute("INSERT INTO assist_agents(id,key_hash) VALUES (?,?) ON CONFLICT(id) DO NOTHING",
                           (device_id, digest))
            if not self.agent_authenticated(handler, device_id):
                handler.send_json(409, {"error": "设备配对密钥不匹配，请使用原有采集端配置"})
                return
            handler.send_json(200, {"ok": True})
            return
        if not self.agent_authenticated(handler, device_id):
            handler.send_json(403, {"error": "设备配对失败"})
            return
        with self.lock:
            self.cleanup()
            if path == "/api/assist/agent/poll":
                self.heartbeats[device_id] = time.monotonic()
                match = next(((key, value) for key, value in self.sessions.items()
                              if value["id"] == device_id and value["state"] in ("pending", "active")), None)
                if not match:
                    handler.send_json(200, {"state": "idle"})
                    return
                session_id, session = match
                session["agent_seen"] = time.monotonic()
                commands, session["commands"] = session["commands"], []
                handler.send_json(200, {"session": session_id, "state": session["state"], "commands": commands})
                return
            session_id = body.get("session")
            session = self.sessions.get(session_id) if isinstance(session_id, str) else None
            if not session or session["id"] != device_id:
                handler.send_json(404, {"error": "会话已结束"})
                return
            if path == "/api/assist/agent/answer":
                if session["state"] != "pending" or type(body.get("accepted")) is not bool:
                    raise ValueError("确认状态无效")
                session["state"] = "active" if body["accepted"] else "declined"
                session["agent_seen"] = time.monotonic()
                session["deadline"] = time.monotonic() + 30
            elif path == "/api/assist/agent/end":
                session["state"] = "ended"
                session["frame"] = ""
                session["commands"] = []
            elif path == "/api/assist/agent/frame":
                if session["state"] != "active":
                    raise ValueError("会话尚未确认")
                width, height, frame = body.get("width"), body.get("height"), body.get("frame")
                if type(width) is not int or type(height) is not int or not 1 <= width <= 4096 or not 1 <= height <= 4096:
                    raise ValueError("图像尺寸无效")
                if not isinstance(frame, str) or len(frame) > 1400000:
                    raise ValueError("图像过大")
                data = base64.b64decode(frame, validate=True)
                if not data.startswith(b"\xff\xd8") or not data.endswith(b"\xff\xd9"):
                    raise ValueError("图像格式无效")
                session.update(frame=frame, width=width, height=height)
            else:
                handler.send_json(404, {"error": "找不到接口"})
                return
        handler.send_json(200, {"ok": True})

    def post(self, handler, path):
        if not self.enabled:
            handler.send_json(403, {"error": "主控端已关闭远程功能"})
            return
        try:
            if path.startswith("/api/assist/agent/"):
                self.agent_post(handler, path)
            else:
                self.viewer_post(handler, path)
        except (ValueError, TypeError, RecursionError, TimeoutError):
            handler.send_json(400, {"error": "远程协助请求无效"})


def wake_packet(mac):
    if not re.fullmatch(r"[0-9a-fA-F]{2}([:-][0-9a-fA-F]{2}){5}", mac):
        raise ValueError("无效网卡地址")
    address = bytes.fromhex(mac.replace(":", "").replace("-", ""))
    if not any(address) or address[0] & 1:
        raise ValueError("无效网卡地址")
    return b"\xff" * 6 + address * 16


def validate_input(command):
    if not isinstance(command, dict):
        raise ValueError("输入无效")
    kind = command.get("kind")
    if kind == "mouse":
        x, y, action = command.get("x"), command.get("y"), command.get("action")
        if type(x) not in (float, int) or type(y) not in (float, int) or not 0 <= x <= 1 or not 0 <= y <= 1:
            raise ValueError("坐标无效")
        if action not in ("move", "left_down", "left_up", "right_down", "right_up", "wheel_up", "wheel_down"):
            raise ValueError("鼠标操作无效")
        return dict(kind=kind, x=x, y=y, action=action)
    if kind == "key":
        key = command.get("key")
        if type(key) is not int or key not in {*range(8, 10), 13, *range(16, 21), 27, *range(32, 47),
                                              *range(48, 91), *range(91, 94), *range(96, 124),
                                              *range(186, 193), *range(219, 223)} or type(command.get("down")) is not bool:
            raise ValueError("按键无效")
        return dict(kind=kind, key=key, down=command["down"])
    if kind == "text":
        text = command.get("text")
        if not isinstance(text, str) or not 0 < len(text) <= 512:
            raise ValueError("文本无效")
        return dict(kind=kind, text=text)
    raise ValueError("输入类型无效")
