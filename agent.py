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


def collect_details(state=None):
    if state is None:
        state = {}
    memory = psutil.virtual_memory()
    details = {
        "hostname": socket.gethostname(), "architecture": platform.machine(),
        "cpu_model": platform.processor(), "cpu_cores": psutil.cpu_count(logical=False) or 0,
        "cpu_threads": psutil.cpu_count() or 0, "memory_total": memory.total, "memory_used": memory.total - memory.available,
        "memory_available": memory.available, "cpu_usage": psutil.cpu_percent(percpu=True),
        "uptime_seconds": max(0, time.time() - psutil.boot_time()), "boot_time": psutil.boot_time(),
        "agent_version": "0.3.1", "disks": [], "networks": [],
    }
    for partition in psutil.disk_partitions():
        try:
            usage = psutil.disk_usage(partition.mountpoint)
            details["disks"].append({
                "path": partition.mountpoint, "fstype": partition.fstype,
                "total_bytes": usage.total, "free_bytes": usage.free, "used_percent": usage.percent,
            })
        except OSError:
            continue
    now = time.monotonic()
    elapsed = now - state.get("at", now)
    counters = psutil.net_io_counters(pernic=True)
    link_status = psutil.net_if_stats()
    for name, addresses in psutil.net_if_addrs().items():
        ipv4 = [address.address for address in addresses if address.family == socket.AF_INET
                and not address.address.startswith("127.")]
        if ipv4:
            mac = next((address.address for address in addresses if address.family == psutil.AF_LINK), "")
            network = {"name": name, "mac": mac, "ipv4": ipv4[:16]}
            current = counters.get(name)
            previous = state.get("networks", {}).get(name)
            if name in link_status:
                network["speed_mbps"] = max(0, link_status[name].speed)
            if current:
                network.update(received_bytes=current.bytes_recv, sent_bytes=current.bytes_sent,
                               receive_errors=current.errin, send_errors=current.errout)
            if current and previous and elapsed > 0 and current.bytes_recv >= previous.bytes_recv and current.bytes_sent >= previous.bytes_sent:
                network.update(receive_rate=(current.bytes_recv-previous.bytes_recv)/elapsed,
                               send_rate=(current.bytes_sent-previous.bytes_sent)/elapsed)
            details["networks"].append(network)
    disks = psutil.disk_io_counters()
    previous_disks = state.get("disks")
    if disks and previous_disks and elapsed > 0 and disks.read_bytes >= previous_disks.read_bytes and disks.write_bytes >= previous_disks.write_bytes:
        details["disk_read_rate"] = (disks.read_bytes-previous_disks.read_bytes)/elapsed
        details["disk_write_rate"] = (disks.write_bytes-previous_disks.write_bytes)/elapsed
        if hasattr(disks, "busy_time"):
            details["disk_active"] = max(0, min(100, (disks.busy_time-previous_disks.busy_time)/elapsed/10))
    processes, applications, identities = [], {}, set()
    for process in psutil.process_iter(["pid", "name", "num_threads", "memory_info", "create_time"]):
        try:
            info = process.info
            if info["memory_info"] is None:
                continue
            item = {"pid": info["pid"], "name": info["name"] or str(info["pid"]),
                    "threads": info["num_threads"] or 0, "working_set": info["memory_info"].rss}
            private = getattr(info["memory_info"], "private", None)
            if private is not None:
                item["private_bytes"] = private
            identity = (info["pid"], info["create_time"])
            cpu = process.cpu_percent() / max(1, psutil.cpu_count() or 1)
            if identity in state.get("processes", set()):
                item["cpu"] = max(0, min(100, cpu))
            identities.add(identity)
            processes.append(item)
            group = applications.setdefault(item["name"], {"name": item["name"], "count": 0, "working_set": 0})
            group["count"] += 1
            group["working_set"] += item["working_set"]
            if "private_bytes" in item:
                group["private_bytes"] = group.get("private_bytes", 0) + item["private_bytes"]
            if "cpu" in item:
                group["cpu"] = min(100, group.get("cpu", 0) + item["cpu"])
        except (psutil.NoSuchProcess, psutil.AccessDenied, psutil.ZombieProcess):
            continue
    by_memory = sorted(processes, key=lambda item: item["working_set"], reverse=True)[:10]
    by_cpu = sorted(processes, key=lambda item: item.get("cpu", -1), reverse=True)[:10]
    details["processes"] = list({item["pid"]: item for item in by_memory + by_cpu}.values())
    details["applications"] = sorted(applications.values(), key=lambda item: item["working_set"], reverse=True)[:256]
    details["process_count"] = len(psutil.pids())
    details["thread_count"] = sum(item["threads"] for item in processes)
    state.update(networks=counters, disks=disks, at=now, processes=identities)
    details["disks"] = details["disks"][:32]
    details["networks"] = details["networks"][:64]
    return details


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
    sampling_state = {}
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
                "details": collect_details(sampling_state),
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
