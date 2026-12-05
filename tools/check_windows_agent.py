"""Verify the Windows GUI agent and real offline-to-online delivery on the Windows runner."""
import base64
import json
import os
from pathlib import Path
import secrets
import socket
import subprocess
import sys
import tempfile
import time
from urllib.request import ProxyHandler, Request, build_opener

ROOT = Path(__file__).resolve().parents[1]


def wait_for(condition, timeout=45):
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        if condition():
            return
        time.sleep(0.2)
    raise RuntimeError("Windows agent verification timed out")


def main():
    executable = Path(sys.argv[1]).resolve()
    with tempfile.TemporaryDirectory() as folder:
        data = Path(folder)
        subprocess.run([str(executable), "-check-startup", "-data", str(data)], check=True, timeout=30)
        with socket.socket() as candidate:
            candidate.bind(("127.0.0.1", 0))
            port = candidate.getsockname()[1]
        token, password = secrets.token_urlsafe(24), secrets.token_urlsafe(24)
        (data / "config.json").write_text(json.dumps({
            "Server": f"http://127.0.0.1:{port}", "Token": token, "ID": "windows-ci", "Name": "Windows CI"
        }))
        assert (executable.parent / "agent.log").is_file()
        assert not (data / "agent.log").exists()
        agent = subprocess.Popen([str(executable), "-background", "-data", str(data)])
        server = None
        try:
            wait_for(lambda: agent.poll() is not None or bool(list((data / "queue").glob("*.json"))))
            if agent.poll() is not None:
                raise RuntimeError("Agent exited before saving an offline sample")
            environment = dict(os.environ, MONITOR_TOKEN=token, MONITOR_PASSWORD=password)
            server = subprocess.Popen([sys.executable, str(ROOT / "server.py"), "--port", str(port),
                                       "--db", str(data / "test.sqlite3")], env=environment)
            opener = build_opener(ProxyHandler({}))
            auth = "Basic " + base64.b64encode(("admin:" + password).encode()).decode()

            def received():
                if agent.poll() is not None or server.poll() is not None:
                    raise RuntimeError("Agent or collector exited unexpectedly")
                try:
                    with opener.open(Request(f"http://127.0.0.1:{port}/api/devices",
                                             headers={"Authorization": auth}), timeout=1) as response:
                        devices = json.load(response)["devices"]
                    if not devices:
                        return False
                    details = devices[0]["details"]
                    assert details["memory_total"] > 0
                    assert details["disks"]
                    assert details["applications"] and details["processes"]
                    assert details["cpu_usage"]
                    assert details["agent_version"] == (ROOT / "VERSION").read_text().strip()
                    return True
                except OSError:
                    return False

            wait_for(received)
            wait_for(lambda: not list((data / "queue").glob("*.json")), timeout=10)
            print("Native settings window, offline queue, reconnect delivery and detailed Windows metrics passed")
        finally:
            for process in (agent, server):
                if process is not None:
                    if process.poll() is None:
                        process.terminate()
                    process.wait(timeout=10)


if __name__ == "__main__":
    main()
