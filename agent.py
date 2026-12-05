import argparse
import json
import math
import os
import platform
import socket
import sys
import time
from pathlib import Path
from urllib.error import HTTPError, URLError
from urllib.request import HTTPRedirectHandler, Request, build_opener

import psutil


class NoRedirect(HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


def main():
    parser = argparse.ArgumentParser(description="局域网电脑状态监控采集端（LanPCMonitor）")
    parser.add_argument("--server", required=True, help="看板服务地址，例如 http://192.168.1.20:3000")
    parser.add_argument("--id", default=socket.gethostname(), help="每台电脑使用唯一 ID")
    parser.add_argument("--name", default=socket.gethostname())
    parser.add_argument("--disk", default=Path.home().anchor, help="监控的磁盘路径")
    parser.add_argument("--interval", type=float, default=15)
    parser.add_argument("--once", action="store_true")
    args = parser.parse_args()
    token = os.getenv("MONITOR_TOKEN")
    if not token or not token.isascii():
        parser.error("请设置 ASCII 格式的 MONITOR_TOKEN")
    if not args.server.startswith(("https://", "http://")):
        parser.error("--server 必须使用 http:// 或 https://")
    if not math.isfinite(args.interval) or args.interval < 1:
        parser.error("--interval 至少为 1 秒")
    endpoint = args.server.rstrip("/") + "/api/report"
    opener = build_opener(NoRedirect)
    while True:
        start = time.monotonic()
        try:
            report = {
                "id": args.id,
                "name": args.name,
                "os": f"{platform.system()} {platform.release()}",
                "cpu": psutil.cpu_percent(interval=1),
                "memory": psutil.virtual_memory().percent,
                "disk": psutil.disk_usage(args.disk).percent,
            }
            request = Request(endpoint, json.dumps(report).encode(), {
                "Content-Type": "application/json",
                "Authorization": f"Bearer {token}",
            })
            with opener.open(request, timeout=10) as response:
                response.read()
            print(f"{args.name} 状态已上报", flush=True)
            if args.once:
                return 0
        except (HTTPError, URLError, OSError, ValueError) as error:
            print(f"上报失败：{error}", file=sys.stderr, flush=True)
            if args.once:
                return 1
        time.sleep(max(0, args.interval - (time.monotonic() - start)))


if __name__ == "__main__":
    try:
        sys.exit(main())
    except KeyboardInterrupt:
        pass
