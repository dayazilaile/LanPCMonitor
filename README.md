# 局域网电脑状态监控（LanPCMonitor）

项目分为采集端和收集端。

- [下载 Windows 64 位采集端](downloads/LanPCMonitor-Agent-Windows.zip)
- [下载收集端](downloads/LanPCMonitor-Collector.zip)

在一台电脑上运行看板服务，在每台需要监控的电脑上运行采集程序。看板显示设备名称、操作系统、在线状态、CPU、内存、磁盘使用率和最近上报时间。

需要 Python 3.10 或更新版本。看板使用 SQLite，保存每台设备最近一次上报的数据。启动服务的目录应有数据库文件的写入权限。

## Windows 设置窗口启动

在 Windows 看板电脑下载收集端压缩包并完整解压，双击 `start-collector.bat`。需要已安装包含 tkinter 的 Python 3.10 或更新版本，Python 官方 Windows 安装程序默认包含该组件。

在弹出的窗口填写上报令牌、看板密码和端口。上报令牌可点击“随机生成”，采集端填写与这里相同的令牌。点击“保存并启动”会自动设置服务进程的环境变量，并在服务可访问后打开浏览器。看板登录用户名为 `admin`，密码为窗口中填写的看板密码。

配置使用 Windows DPAPI 加密保存到 `%LOCALAPPDATA%\LanPCMonitor\collector-settings.json`，再次打开会自动填入，点击“保存并启动”即可运行。原有数据库继续保存在 `server.py` 所在目录，日志保存在 `%LOCALAPPDATA%\LanPCMonitor\collector.log`。运行期间保持设置窗口开启，点击“停止服务”后可以修改配置并重新启动。关闭窗口时会提示停止本窗口启动的服务。

看板默认端口为 3000，其他设备使用看板电脑的局域网 IP 和设置的端口访问。Windows 防火墙提示时允许专用网络通信。

## 启动窗口未出现时（v0.1.2）

请完整解压最新版收集端，双击 `start-collector.bat`。启动器会检查 Python 3.10 及以上版本和必要文件。如果设置窗口打开失败，会保留错误并自动用记事本打开启动日志，路径为 `%LOCALAPPDATA%\LanPCMonitor\collector-startup.log`。缺少 Python 时会提示安装地址，缺少 tkinter 时请修复 Python 并启用 Tcl/Tk。

设置窗口出现后，填写上报令牌和看板密码，点击“保存并启动”。服务验证成功后才会打开网页。此后若服务启动失败，可查看 `%LOCALAPPDATA%\LanPCMonitor\collector.log`。请保持设置窗口开启。

## 启动看板

在看板电脑进入项目目录。分别设置强随机的上报令牌和看板密码，例如用 `python -c "import secrets; print(secrets.token_urlsafe(32))"` 生成。以下占位符须替换为实际值。

Linux / macOS

```sh
export MONITOR_TOKEN='替换为上报令牌'
export MONITOR_PASSWORD='替换为看板密码'
python server.py --host 0.0.0.0
```

Windows PowerShell

```powershell
$env:MONITOR_TOKEN = '替换为上报令牌'
$env:MONITOR_PASSWORD = '替换为看板密码'
python server.py --host 0.0.0.0
```

在看板电脑打开 `http://127.0.0.1:3000`，用用户名 `admin` 和看板密码登录。其他电脑使用看板电脑的局域网 IP，例如 `http://192.168.1.20:3000`。确保防火墙允许受信任的局域网设备访问 TCP 3000。跨网络访问时，使用带 TLS 的反向代理或受信任的 VPN，避免在公网直接暴露 HTTP 服务。

## 接入设备

把 `agent.py` 和 `requirements.txt` 复制到需要监控的 Windows、macOS 或 Linux 电脑。在该电脑运行：

```sh
python -m pip install -r requirements.txt
```

按前面的系统命令设置与服务端相同的 `MONITOR_TOKEN`，然后运行：

```sh
python agent.py --server http://192.168.1.20:3000 --id office-01 --name "办公室电脑"
```

请将地址替换成看板的实际地址，并为每台电脑指定不同的 `--id`。默认每 15 秒上报一次，连续 45 秒没有收到上报的设备会标为离线。可用 `--disk` 选择磁盘路径，默认统计用户主目录所在盘符或系统根目录。采集程序需持续运行，`--once` 可用于单次连通性检查。

## Windows 64 位独立采集程序

先用本版本的 `server.py` 更新看板服务并重启，原数据库会自动增加历史表。

- **直接运行**。双击 `LanPCMonitor.exe`，按提示输入看板电脑的局域网 IP（HTTP 默认端口 3000）或完整的 HTTP(S) 地址，再输入服务端设置的 `MONITOR_TOKEN`。这台电脑无需安装 Python。请保持程序运行。再次打开会读取已保存的配置，使用 `LanPCMonitor.exe -configure` 可更改地址和令牌。
- **开机自启**。将 `LanPCMonitor.exe` 与 `install.ps1` 一起解压到同一个目录，在管理员 PowerShell 进入该目录后运行 `.\install.ps1`，按提示填写地址和令牌。脚本会复制程序、立即启动后台采集，并注册 Windows 开机任务 `DeviceMonitor`。任务会在系统启动时运行，无需用户登录。已安装时请关闭手工启动的采集窗口。
- **修改开机任务配置**。在管理员 PowerShell 运行以下命令。请确保新地址还是原来存放该设备历史记录的看板，或确认将本地待上传记录发送到新看板。

```powershell
Stop-ScheduledTask -TaskName DeviceMonitor
$directory = Join-Path $env:ProgramFiles 'DeviceMonitor'
& (Join-Path $directory 'LanPCMonitor.exe') -data (Join-Path $directory 'data') -configure
Start-ScheduledTask -TaskName DeviceMonitor
```

Windows EXE 每 15 秒采样，先保存到本机 `queue` 目录，再每 5 秒尝试发送，每批最多 100 条。收到服务端确认后才从队列删除，网络恢复后会连续补传积压记录。看板按实际采样时间保存，设备列表里的「查看」可查看最近 100 条。存储空间需足够保留断网期间的记录。

手工运行的数据目录为 `%LOCALAPPDATA%\DeviceMonitor`，开机任务的数据目录为 `%ProgramFiles%\DeviceMonitor\data`。如需停用开机任务，可用管理员 PowerShell 执行 `Stop-ScheduledTask -TaskName DeviceMonitor` 和 `Disable-ScheduledTask -TaskName DeviceMonitor`，本地记录仍保留。旧 Python 采集程序继续支持单条上报。
