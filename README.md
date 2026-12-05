# 局域网电脑状态监控（LanPCMonitor）

项目分为采集端和收集端。

- **看板电脑**：[下载最新 Windows 64 位看板](https://github.com/dayazilaile/LanPCMonitor/releases/latest)，解压后运行 `LanPCMonitor-Collector.exe`。
- **被监控的电脑**：[下载 Windows 64 位采集端](downloads/LanPCMonitor-Agent-Windows.zip)。
- [下载源码收集端](downloads/LanPCMonitor-Collector.zip)（需要 Python）。

在一台电脑上运行看板服务，在每台需要监控的电脑上运行采集程序。看板显示在线状态、资源使用情况和完整设备资料，支持查看分区、网络和采样历史。

需要 Python 3.10 或更新版本。看板使用 SQLite，保存每台设备最近一次上报的数据。启动服务的目录应有数据库文件的写入权限。

## Windows 看板启动（v0.2.0）

1. 在最新版本页面下载 `LanPCMonitor-Collector-Windows-v0.2.0.zip`，选择“全部解压”。
2. 进入解压得到的 `LanPCMonitor-Collector-v0.2.0` 文件夹，双击 `LanPCMonitor-Collector.exe`。
3. 在弹出的设置窗口填写上报令牌、看板密码和端口，点击“保存并启动”。令牌可点击“随机生成”，采集端使用相同令牌。
4. 服务就绪后自动打开浏览器，使用用户名 `admin` 和设置的看板密码登录。默认端口为 3000。

独立版包含 Python 和窗口运行库，请保留 EXE 同目录的 `_internal` 文件夹。关闭或最小化设置窗口会收起到右下角托盘，服务继续运行。右键托盘图标可以恢复窗口、打开看板或退出服务；点击“停止服务”后可以修改配置并重新启动。托盘不可用时会保留窗口。窗口标题显示项目名称与版本号。

配置通过 Windows DPAPI 加密保存在 `%LOCALAPPDATA%\LanPCMonitor\collector-settings.json`。下次启动会自动填入。数据库保存在 EXE 同目录的 `devices.sqlite3`。更新时先停止旧服务，再将原有数据库复制到新目录以保留记录。Windows 防火墙提示时允许专用网络通信。

源码启动方式为双击 `start-collector.bat`，需要含 tkinter 的 Python 3.10 或更新版本。启动器会验证 Python 版本及必要文件，优先打开同目录独立 EXE。源码启动失败会显示错误提示并打开日志，避免错误随窗口关闭而丢失。

日志位于 `%LOCALAPPDATA%\LanPCMonitor`，`collector-launcher.log` 记录源码启动器诊断，`collector-startup.log` 记录窗口初始化异常，`collector.log` 记录服务运行信息。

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

## Windows 64 位采集端与安装

先更新控制端到 v0.2.0，再在需要监控的电脑上更新采集端。旧采集端上报仍能显示基础指标，升级后可查看完整资料。

1. 从最新版本页面下载 `LanPCMonitor-Agent-Windows-v0.2.0.zip` 并完整解压。
2. 双击 `LanPCMonitor.exe`，在设置窗口填入主控地址、相同的上报令牌和设备名称。
3. 点击“保存并采集”立即运行，或点击“安装并登录自启”将程序复制到当前用户目录并设置自启。
4. 关闭或最小化窗口会收起到右下角托盘。双击托盘图标可恢复设置，右键可打开控制端网页或退出采集端。

安装入口也可以双击 `install-agent.bat`，无需管理员权限。原 `install.ps1` 保留为兼容入口，同样会打开安装设置窗口。

运行时如需改地址或令牌，打开托盘设置，先点击“暂停 / 修改配置”，填写后再次保存。更换控制端会把当前本机队列发送到新地址，请确认新地址属于自己的收集服务。

Windows EXE 每 15 秒采样，先保存到本机队列，再每 5 秒尝试发送，每批最多 100 条。收到服务端确认后才删除待传记录。网络恢复后会连续补传，重启程序也会读取原有队列。保留足够磁盘空间存储离线记录。

配置、队列和安装文件位于 `%LOCALAPPDATA%\DeviceMonitor`。安装后在当前用户登录 Windows 时自动启动；退出当前用户后停止。旧版本如果使用了 SYSTEM 开机任务 `DeviceMonitor`，请先由管理员停止并禁用旧任务，再使用新版用户安装。原 `%ProgramFiles%\DeviceMonitor\data` 中的离线队列仍需保留，可由管理员迁移到当前用户数据目录。普通手工运行的旧配置、队列使用相同目录，可继续读取。

停用登录自启可在 Windows“任务管理器 → 启动应用”中禁用 LanPCMonitor，或删除当前用户注册表 `HKCU\Software\Microsoft\Windows\CurrentVersion\Run` 中的 `LanPCMonitor` 值。右键托盘“退出采集端”结束本次运行。

## 详细电脑资料

点击看板中的电脑名称可查看下列信息。Windows 独立采集端使用系统 API 采样，硬件型号通过本机 CIM 查询一次；CIM 不可用时其余采样仍继续，缺少的字段显示“未上报”。

| 类别 | 信息 |
| --- | --- |
| 设备与系统 | 电脑名称、设备 ID、厂商、型号、序列号、系统版本、架构、开机时长、采集端版本 |
| CPU | 型号、物理核心、逻辑线程、标称频率、实时占用率 |
| 内存 | 总容量、已用容量、使用率 |
| 显示适配器 | 系统识别的显示适配器名称 |
| 存储 | 各本地固定分区的盘符、文件系统、总容量、可用容量、使用率 |
| 网络 | 活跃网络接口名称、IPv4 地址、MAC 地址 |
| 历史 | 按实际采样时间排列的最近 100 条 CPU、内存和监控盘使用率 |

Python 采集端支持容量、分区、网络和开机时长等信息，硬件型号字段按平台可用信息显示。

## 远程桌面连接

设备详情里的“远程桌面连接”可以选择该设备上报的 IPv4 地址，下载 `.rdp` 连接文件。在 Windows 上打开该文件，使用被控电脑的 Windows 账号和密码连接。

该入口使用 Windows 自带远程桌面。被控电脑须支持并启用远程桌面，防火墙允许连接，账号具有远程登录权限。Windows 家庭版通常不能作为远程桌面主机，手机需使用支持 RDP 的客户端打开连接文件。

## 从源码构建 Windows 采集端

使用 Go 1.24 或更新版本，在 Windows 进入 `windows-agent` 目录执行：

```powershell
$env:GO111MODULE = 'off'
go test -v
go build -trimpath -ldflags="-s -w -H windowsgui" -o LanPCMonitor.exe .
```

版本标签会触发 GitHub Actions，在 Windows 上运行单元测试、原生窗口与离线补传检查，再构建并发布两端安装包。
