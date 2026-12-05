"""Keep source downloads and standalone Windows releases aligned with VERSION."""
import argparse
import os
from pathlib import Path
import zipfile

ROOT = Path(__file__).resolve().parents[1]


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--windows', action='store_true')
    args = parser.parse_args()
    version = (ROOT / 'VERSION').read_text(encoding='utf-8').strip()
    if os.getenv('GITHUB_REF_TYPE') == 'tag' and os.getenv('GITHUB_REF_NAME') != 'v' + version:
        raise RuntimeError('Git tag and VERSION do not match')
    source = ROOT / 'downloads' / 'LanPCMonitor-Collector.zip'
    with zipfile.ZipFile(source, 'w', zipfile.ZIP_DEFLATED) as archive:
        for name in ['server.py', 'dashboard.html', 'dashboard.js', 'assistance.js', 'assistance.py', 'setup_collector.py', 'device_details.py', 'windows_tray.py', 'start-collector.bat', 'README.md', 'VERSION']:
            data = (ROOT / name).read_bytes()
            if name.endswith('.bat'):
                data = data.replace(b'\r\n', b'\n').replace(b'\n', b'\r\n')
            archive.writestr(name, data)
    with zipfile.ZipFile(source) as archive:
        assert archive.testzip() is None
    if not args.windows:
        return
    directory = ROOT / 'dist' / 'LanPCMonitor-Collector'
    if not (directory / 'LanPCMonitor-Collector.exe').is_file() or not (directory / '_internal').is_dir():
        raise RuntimeError('The standalone Windows application has not been built')
    target = ROOT / 'dist' / f'LanPCMonitor-Collector-Windows-v{version}.zip'
    prefix = f'LanPCMonitor-Collector-v{version}'
    instructions = f'''LanPCMonitor v{version} 局域网电脑状态监控

1. 完整解压后，双击 LanPCMonitor-Collector.exe。
2. 填写上报令牌、看板密码和端口，点击“保存并启动”。
3. 看板登录用户名为 admin，密码为你刚设置的密码。

此包已包含 Python 和窗口运行库，保留 _internal 文件夹。
采集端使用同一个上报令牌。关闭或最小化设置窗口可收起到右下角托盘，右键托盘图标可打开窗口或退出服务。
默认端口为 3000，其他电脑使用看板电脑的局域网 IP 访问。
Windows 防火墙提示时允许专用网络通信。

配置位于 %LOCALAPPDATA%\\LanPCMonitor。日志位于 EXE 同目录。
数据库 devices.sqlite3 位于 EXE 同目录。
'''
    with zipfile.ZipFile(target, 'w', zipfile.ZIP_DEFLATED) as archive:
        for path in directory.rglob('*'):
            if path.is_file() and path.suffix.lower() != ".log":
                archive.write(path, prefix + '/' + path.relative_to(directory).as_posix())
        archive.writestr(prefix + '/VERSION', version + '\n')
        archive.writestr(prefix + '/使用说明.txt', instructions.encode('utf-8-sig'))
    with zipfile.ZipFile(target) as archive:
        assert archive.testzip() is None
    print(target)
    agent = ROOT / 'dist' / f'LanPCMonitor-Agent-Windows-v{version}.zip'
    with zipfile.ZipFile(agent, 'w', zipfile.ZIP_DEFLATED) as archive:
        archive.write(ROOT / 'dist' / 'LanPCMonitor.exe', 'LanPCMonitor.exe')
        for name in ['install-agent.bat', 'install.ps1']:
            archive.writestr(name, (ROOT / 'windows-agent' / name).read_bytes().replace(b'\r\n', b'\n').replace(b'\n', b'\r\n'))
        archive.write(ROOT / 'README.md', 'README.md')
    print(agent)


if __name__ == '__main__':
    main()
