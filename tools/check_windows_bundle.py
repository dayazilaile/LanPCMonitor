"""Exercise the packaged GUI dependency check and embedded collector server on Windows."""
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


def main():
    executable = Path(sys.argv[1]).resolve()
    check = subprocess.Popen([str(executable), '--check-startup'])
    try:
        if check.wait(timeout=30) != 0:
            raise RuntimeError('Packaged GUI/DPAPI check failed')
    finally:
        if check.poll() is None:
            check.kill()
            check.wait()
    with tempfile.TemporaryDirectory() as directory, socket.socket() as candidate:
        candidate.bind(('127.0.0.1', 0))
        port = candidate.getsockname()[1]
        candidate.close()
        token, password = secrets.token_urlsafe(32), secrets.token_urlsafe(32)
        environment = {**os.environ, 'MONITOR_TOKEN': token, 'MONITOR_PASSWORD': password}
        server = subprocess.Popen([str(executable), '--run-server', '--host', '127.0.0.1',
                                   '--port', str(port), '--db', str(Path(directory) / 'test.sqlite3')], env=environment)
        opener = build_opener(ProxyHandler({}))
        auth = 'Basic ' + base64.b64encode(('admin:' + password).encode()).decode()
        deadline = time.monotonic() + 30
        try:
            while time.monotonic() < deadline:
                if server.poll() is not None:
                    raise RuntimeError('Packaged collector exited early')
                try:
                    request = Request(f'http://127.0.0.1:{port}/api/devices', headers={'Authorization': auth})
                    with opener.open(request, timeout=1) as response:
                        assert json.load(response) == {'devices': []}
                    report = {'id': 'bundle-check', 'name': 'Bundle check', 'os': 'Windows',
                              'cpu': 1, 'memory': 2, 'disk': 3}
                    request = Request(f'http://127.0.0.1:{port}/api/report', data=json.dumps(report).encode(),
                                      headers={'Content-Type': 'application/json', 'Authorization': 'Bearer ' + token})
                    with opener.open(request, timeout=2) as response:
                        assert json.load(response) == {'ok': True}
                    assert (executable.parent / 'collector.log').is_file()
                    assert not (Path(directory) / 'collector.log').exists()
                    print('Packaged GUI, DPAPI, server login and reporting passed')
                    return
                except OSError:
                    time.sleep(0.2)
            raise RuntimeError('Packaged collector readiness timed out')
        finally:
            if server.poll() is None:
                server.terminate()
            server.wait(timeout=10)


if __name__ == '__main__':
    main()
