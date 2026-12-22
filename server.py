import argparse
import base64
import json
import math
import os
import secrets
import socket
import sqlite3
import sys
import time
from contextlib import closing
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from urllib.parse import parse_qs, urlsplit

from device_details import read_details
from assistance import Assistance

ROOT = Path(__file__).resolve().parent
MAX_BODY = 2097152
MAX_BATCH = 100


def read_report(report):
    if not isinstance(report, dict):
        raise ValueError
    result = {}
    for key in ("id", "name", "os"):
        value = report.get(key)
        if not isinstance(value, str) or not value.strip() or len(value) > 128:
            raise ValueError
        result[key] = value.strip()
    for key in ("cpu", "memory", "disk"):
        value = report.get(key)
        if type(value) not in (int, float) or not 0 <= value <= 100:
            raise ValueError
        result[key] = value
    if "details" in report:
        result["details"] = read_details(report["details"])
    return result


def read_sample(payload):
    report = read_report(payload)
    sample_id = payload.get("sample_id")
    sampled_at = payload.get("sampled_at")
    if not isinstance(sample_id, str) or not 0 < len(sample_id) <= 64:
        raise ValueError
    if type(sampled_at) not in (int, float) or not 0 < sampled_at <= 253402300799:
        raise ValueError
    return {**report, "sample_id": sample_id, "sampled_at": sampled_at}


def history_record(report):
    # Keep the time series compact. Current full inventory stays in devices.
    result = {key: value for key, value in report.items() if key != "details"}
    details = report.get("details", {})
    metrics = {key: details[key] for key in (
        "memory_used", "memory_available", "memory_total", "current_mhz", "process_count",
        "disk_active", "disk_read_rate", "disk_write_rate",
    ) if key in details}
    for field in ("receive_rate", "send_rate"):
        rates = [nic[field] for nic in details.get("networks", []) if field in nic]
        if rates:
            metrics["network_" + field] = sum(rates)
    if metrics:
        result["details"] = metrics
    return result


class MonitorServer(ThreadingHTTPServer):
    # Windows SO_REUSEADDR permits conflicting listeners. Own the selected port exclusively.
    allow_reuse_address = os.name != 'nt'

    def server_bind(self):
        if os.name == 'nt':
            self.socket.setsockopt(socket.SOL_SOCKET, socket.SO_EXCLUSIVEADDRUSE, 1)
        super().server_bind()


class Handler(BaseHTTPRequestHandler):
    def send_body(self, status, body, content_type, headers=None):
        self.send_response(status)
        self.send_header("Content-Type", content_type)
        self.send_header("Content-Length", str(len(body)))
        self.send_header("Cache-Control", "no-store")
        self.send_header("X-Content-Type-Options", "nosniff")
        for name, value in (headers or {}).items():
            self.send_header(name, value)
        self.end_headers()
        self.wfile.write(body)

    def send_json(self, status, data, headers=None):
        self.send_body(status, json.dumps(data).encode(), "application/json", headers)

    def authorized(self, expected):
        actual = self.headers.get("Authorization", "").encode()
        return secrets.compare_digest(actual, expected)

    def do_GET(self):
        if not self.authorized(self.server.viewer_auth):
            self.send_json(401, {"error": "需要登录"}, {
                "WWW-Authenticate": 'Basic realm="LanPCMonitor", charset="UTF-8"'
            })
            return
        path = urlsplit(self.path).path
        if self.server.assistance.viewer_get(self, path, parse_qs(urlsplit(self.path).query)):
            return
        if path == "/":
            self.send_body(200, self.server.page, "text/html; charset=utf-8")
        elif path in ("/dashboard.js", "/assistance.js"):
            self.send_body(200, self.server.scripts[path], "application/javascript; charset=utf-8")
        elif path == "/api/devices":
            with closing(sqlite3.connect(self.server.database)) as db:
                rows = db.execute("SELECT report, seen FROM devices ORDER BY seen DESC").fetchall()
            now = time.time()
            connected = self.server.assistance.devices_status()
            devices = [json.loads(report) | {"seen": seen, "online": now - seen < self.server.offline_after}
                       for report, seen in rows]
            for device in devices:
                device["assist_connected"] = device["id"] in connected
            self.send_json(200, {"devices": devices})
        elif path == "/api/history":
            query = parse_qs(urlsplit(self.path).query)
            device = query.get("id", [""])[0]
            minutes = query.get("minutes", [None])[0]
            if minutes is not None and minutes not in ("10", "60", "360", "1440"):
                self.send_json(400, {"error": "历史范围无效"})
                return
            with closing(sqlite3.connect(self.server.database)) as db:
                if minutes is None:
                    rows = db.execute(
                        "SELECT report FROM samples WHERE device_id = ? ORDER BY sampled_at DESC LIMIT 100",
                        (device,),
                    ).fetchall()
                else:
                    interval = max(15, int(minutes) * 60 / 720)
                    now = time.time()
                    rows = db.execute("""
                        SELECT report FROM (
                            SELECT report, sampled_at,
                            ROW_NUMBER() OVER (
                                PARTITION BY CAST(sampled_at / ? AS INTEGER)
                                ORDER BY sampled_at DESC, sample_id DESC
                            ) AS position
                            FROM samples WHERE device_id=? AND sampled_at>=? AND sampled_at<=?
                        ) WHERE position=1 ORDER BY sampled_at ASC LIMIT 720
                    """, (interval, device, now - int(minutes)*60, now+120)).fetchall()
            self.send_json(200, {"samples": [json.loads(row[0]) for row in rows]})
        else:
            self.send_json(404, {"error": "找不到页面"})

    def do_POST(self):
        path = urlsplit(self.path).path
        if path.startswith("/api/assist/"):
            self.server.assistance.post(self, path)
            return
        if path not in ("/api/report", "/api/reports"):
            self.send_json(404, {"error": "找不到接口"})
            return
        if not self.authorized(self.server.agent_auth):
            self.send_json(401, {"error": "上报令牌无效"})
            return
        try:
            length = int(self.headers.get("Content-Length", "0"))
            if not 0 < length <= MAX_BODY:
                raise ValueError
            self.connection.settimeout(10)
            payload = json.loads(self.rfile.read(length))
            if path == "/api/reports":
                if not isinstance(payload, list) or not 0 < len(payload) <= MAX_BATCH:
                    raise ValueError
                reports = [read_sample(item) for item in payload]
                if len({item["id"] for item in reports}) != 1:
                    raise ValueError
            else:
                reports = [read_report(payload)]
        except (ValueError, TimeoutError, RecursionError):
            self.send_json(400, {"error": "上报数据无效"})
            return
        with closing(sqlite3.connect(self.server.database)) as db, db:
            seen = time.time()
            if path == "/api/report":
                reports[0].update(sample_id=secrets.token_hex(16), sampled_at=seen)
            db.executemany("""
                INSERT INTO samples (device_id, sample_id, sampled_at, report)
                VALUES (?, ?, ?, ?) ON CONFLICT(device_id, sample_id) DO NOTHING
            """, [(r["id"], r["sample_id"], r["sampled_at"], json.dumps(history_record(r))) for r in reports])
            report = max(reports, key=lambda item: item["sampled_at"])
            existing = db.execute("SELECT report FROM devices WHERE id=?", (report["id"],)).fetchone()
            if existing:
                previous = json.loads(existing[0])
                if previous.get("sampled_at", 0) >= report["sampled_at"]:
                    report = previous
            db.execute("""
                INSERT INTO devices (id, report, seen) VALUES (?, ?, ?)
                ON CONFLICT(id) DO UPDATE SET report=excluded.report, seen=excluded.seen
            """, (report["id"], json.dumps(report), seen))
        self.send_json(200, {"ok": True})


def main():
    # The source entry point also runs on Windows systems with a non-Unicode console encoding.
    for stream in (sys.stdout, sys.stderr):
        if hasattr(stream, "reconfigure"):
            stream.reconfigure(encoding="utf-8", errors="backslashreplace")
    parser = argparse.ArgumentParser(description="运行局域网电脑状态监控收集端（LanPCMonitor）")
    parser.add_argument("--host", default="127.0.0.1")
    parser.add_argument("--port", type=int, default=3000)
    parser.add_argument("--db", default=ROOT / "devices.sqlite3", type=Path)
    parser.add_argument("--offline-after", type=float, default=45)
    parser.add_argument("--disable-remote", action="store_true", help="关闭网页协助与局域网唤醒")
    args = parser.parse_args()
    if not math.isfinite(args.offline_after) or args.offline_after <= 0:
        parser.error("--offline-after 必须是正数")
    token = os.getenv("MONITOR_TOKEN")
    password = os.getenv("MONITOR_PASSWORD")
    if not token or not token.isascii() or not password:
        parser.error("请设置 ASCII 格式的 MONITOR_TOKEN 和看板密码 MONITOR_PASSWORD")
    with closing(sqlite3.connect(args.db)) as db, db:
        db.execute("CREATE TABLE IF NOT EXISTS devices (id TEXT PRIMARY KEY, report TEXT NOT NULL, seen REAL NOT NULL)")
        db.execute("""
            CREATE TABLE IF NOT EXISTS samples (
                device_id TEXT NOT NULL, sample_id TEXT NOT NULL,
                sampled_at REAL NOT NULL, report TEXT NOT NULL,
                PRIMARY KEY (device_id, sample_id)
            )
        """)
        db.execute("CREATE INDEX IF NOT EXISTS samples_by_time ON samples (device_id, sampled_at DESC)")
    with MonitorServer((args.host, args.port), Handler) as server:
        server.assistance = Assistance(args.db, enabled=not args.disable_remote)
        server.viewer_auth = b"Basic " + base64.b64encode(f"admin:{password}".encode())
        server.agent_auth = f"Bearer {token}".encode()
        server.database = args.db
        server.offline_after = args.offline_after
        server.page = (ROOT / "dashboard.html").read_bytes()
        server.scripts = {"/" + name: (ROOT / name).read_bytes() for name in ("dashboard.js", "assistance.js")}
        print(f"看板已监听 {args.host}:{server.server_port}", flush=True)
        try:
            server.serve_forever()
        except KeyboardInterrupt:
            pass


if __name__ == "__main__":
    main()
