# 局域网电脑状态监控（LanPCMonitor）

项目分为采集端和收集端。

- **看板电脑**：[下载最新 Windows 64 位看板](https://github.com/dayazilaile/LanPCMonitor/releases/latest)，解压后运行 `LanPCMonitor-Collector.exe`。
- **被监控的电脑**：[下载 Windows 64 位采集端](downloads/LanPCMonitor-Agent-Windows.zip)。
- [下载源码收集端](downloads/LanPCMonitor-Collector.zip)（需要 Python）。

在一台电脑上运行看板服务，在每台需要监控的电脑上运行采集程序。看板显示在线状态、资源使用情况和完整设备资料，支持查看分区、网络和采样历史。

从源码运行需要 Python 3.10 或更新版本。看板使用 SQLite，保存每台设备的最新状态和历史采样。启动服务的目录应有数据库文件的写入权限。

## Windows 看板启动（v0.3.2）

1. 在最新版本页面下载 `LanPCMonitor-Collector-Windows-v0.3.2.zip`，选择“全部解压”。
2. 进入解压得到的 `LanPCMonitor-Collector-v0.3.2` 文件夹，双击 `LanPCMonitor-Collector.exe`。
3. 在弹出的设置窗口填写上报令牌、看板密码和端口，点击“保存并启动”。令牌可点击“随机生成”，采集端使用相同令牌。
4. 服务就绪后自动打开浏览器，使用用户名 `admin` 和设置的看板密码登录。默认端口为 3000。

独立版包含 Python 和窗口运行库，请保留 EXE 同目录的 `_internal` 文件夹。关闭或最小化设置窗口会收起到右下角托盘，服务继续运行。右键托盘图标可以恢复窗口、打开看板或退出服务；点击“停止服务”后可以修改配置并重新启动。托盘不可用时会保留窗口。窗口标题显示项目名称与版本号。

配置通过 Windows DPAPI 加密保存在 `%LOCALAPPDATA%\LanPCMonitor\collector-settings.json`。下次启动会自动填入。数据库保存在 EXE 同目录的 `devices.sqlite3`。更新时先停止旧服务，再将原有数据库复制到新目录以保留记录。Windows 防火墙提示时允许专用网络通信。

源码启动方式为双击 `start-collector.bat`，需要含 tkinter 的 Python 3.10 或更新版本。启动器会验证 Python 版本及必要文件，优先打开同目录独立 EXE。源码启动失败会显示错误提示并打开日志，避免错误随窗口关闭而丢失。

控制端日志位于软件根目录（EXE 或源码启动脚本所在目录），`collector-launcher.log` 记录源码启动器诊断，`collector-startup.log` 记录窗口初始化异常，`collector.log` 记录服务运行信息。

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

先停止旧控制端和采集端，再更新两端到 v0.3.2。旧采集端上报仍能显示基础指标，升级后可查看完整资料。

1. 从最新版本页面下载 `LanPCMonitor-Agent-Windows-v0.3.2.zip` 并完整解压。
2. 双击 `LanPCMonitor.exe`，在设置窗口填入主控地址、相同的上报令牌和设备名称。
3. 点击“保存并采集”立即运行，或点击“安装并登录自启”将程序复制到当前用户目录并设置自启。
4. 关闭或最小化窗口会收起到右下角托盘。双击托盘图标可恢复设置，右键可打开控制端网页或退出采集端。

安装入口也可以双击 `install-agent.bat`，无需管理员权限。原 `install.ps1` 保留为兼容入口，同样会打开安装设置窗口。

运行时如需改地址或令牌，打开托盘设置，先点击“暂停 / 修改配置”，填写后再次保存。更换控制端会把当前本机队列发送到新地址，请确认新地址属于自己的收集服务。

Windows EXE 每 15 秒采样，先保存到本机队列，再每 5 秒尝试发送，每批最多 100 条。收到服务端确认后才删除待传记录。网络恢复后会连续补传，重启程序也会读取原有队列。保留足够磁盘空间存储离线记录。

配置、队列和安装文件位于 `%LOCALAPPDATA%\DeviceMonitor`。安装后在当前用户登录 Windows 时自动启动；退出当前用户后停止。旧版本如果使用了 SYSTEM 开机任务 `DeviceMonitor`，请先由管理员停止并禁用旧任务，再使用新版用户安装。原 `%ProgramFiles%\DeviceMonitor\data` 中的离线队列仍需保留，可由管理员迁移到当前用户数据目录。普通手工运行的旧配置、队列使用相同目录，可继续读取。

停用登录自启可在 Windows“任务管理器 → 启动应用”中禁用 LanPCMonitor，或删除当前用户注册表 `HKCU\Software\Microsoft\Windows\CurrentVersion\Run` 中的 `LanPCMonitor` 值。右键托盘“退出采集端”结束本次运行。

## 日志位置

控制端在软件根目录保存 `collector.log`、`collector-startup.log` 和 `collector-launcher.log`，分别记录服务运行、窗口初始化异常和源码启动器诊断。Windows 采集端在 `LanPCMonitor.exe` 同目录保存 `agent.log`，记录启动、上传状态和错误。

即使从其他工作目录启动，或通过 `-data` 指定配置与队列目录，采集端日志也保存在 EXE 同目录。安装后，日志位于实际安装的 EXE 同目录。请确保软件根目录允许当前用户写入。

## 性能趋势与应用占用

点击电脑名称打开详情，包含三个页签：

- **性能趋势**。CPU、内存、磁盘活动、磁盘读写和网络收发速率的折线图。可以切换最近 10 分钟、1 小时、6 小时、24 小时。横轴使用实际采样时间，断网和缺少数据的时段断开显示；长时间范围最多显示 720 个时间段的最近样本。
- **应用与进程**。默认按同名进程汇总应用占用，可以按内存、CPU 或名称排序；高占用进程页显示 CPU 与内存靠前的进程及 PID。当前显示的是最近收到的采样，CPU 和网络速率在第二次采样后可用。
- **硬件资料**。处理器插槽、型号、核心线程、缓存、虚拟化状态，逻辑处理器占用，内存条的插槽、类型、容量、配置速度、厂商与型号，物理磁盘、分区、网卡、显卡驱动和系统资料。

Windows EXE 每 15 秒采样，网页约每 5 秒读取一次已上报状态。进程占用限于当前 Windows 用户有权读取的进程。应用按进程名称归组，内存“工作集”和“专用提交”分别显示。硬件型号在采集端启动时查询，重新启动采集端可刷新硬件清单。硬件或驱动未提供的信息显示“未上报”。

为控制历史存储量，历史记录保存资源曲线所需的动态指标，硬件资料、应用与进程列表保存最近一次完整采样。旧历史记录仍可读取。

## 远程连接

在主控窗口勾选「允许网页远程协助与局域网唤醒」后启动。已有服务可先停止再修改。网页协助和看板共用主控填写的服务端口，默认是 3000。改端口后，把每台采集端的主控地址同步改为新端口。源码服务可用 `--disable-remote` 关闭网页协助和唤醒。

### 网页协助

1. 在被控电脑的采集端点「暂停 / 修改配置」，勾选「启用网页远程协助」，保存后继续采集。
2. 在主控看板打开设备详情和「远程连接」。等状态显示通道已连接，再点「请求查看并操作桌面」。
3. 被控电脑确认后，网页会显示对方当前桌面，并可操作键鼠。中文输入可用文本发送框。设备若要关机或重启，请通过对方桌面的 Windows 电源菜单操作。修改系统设置受当前登录账号的权限约束。
4. 网页或被控电脑的托盘都可结束协助。会话最长 30 分钟，适用于已登录的 Windows 普通桌面。登录界面、锁屏和 UAC 安全桌面受 Windows 限制。

如果采集有数据但协助通道未连通，请检查双方开关，并核对采集端填写的主控 IP、端口和上报令牌。协助通过采集端连接主控，无需被控电脑开启 Windows RDP。画面与键鼠输入在内存中转发，跨不受信任网络时使用 HTTPS 或受信任 VPN。

### Windows 远程桌面（RDP）

在被控电脑的采集端点击「打开 Windows 远程桌面设置」，在 Windows 中启用远程桌面并授权账户。Windows 家庭版通常只能作为客户端。采集端会读取 Windows 配置中的 RDP 端口，核对本机是否能连接该端口，并把结果上报。主控看板会自动填入端口，也可在生成连接文件前修改。下载后用支持 RDP 的客户端打开，以 Windows 账号登录。

RDP 默认端口是 3389。要修改被控电脑实际监听的端口，请在被控电脑本机按微软的步骤修改并配置相应的 Windows 防火墙规则。改好后，等待下一次采样更新看板。 [微软端口修改说明](https://learn.microsoft.com/en-us/windows-server/remote/remote-desktop-services/remotepc/change-listening-port)

被控端本机检测通过后，如果另一台 Windows 电脑仍连不上，可在那台电脑的 PowerShell 运行 `Test-NetConnection <被控电脑IP> -Port <RDP端口>`，检查两台电脑之间的端口是否能通。

### 局域网唤醒

先在被控电脑的 BIOS/UEFI 和网卡中启用 Wake-on-LAN，再勾选采集端的「允许主控通过局域网唤醒此电脑」。等采集端成功上报一次，电脑离线后即可在「远程连接」中选择此前登记的网卡并发送唤醒包。主控应位于同一广播域，通常需要有线网卡。实际支持的休眠或关机状态取决于硬件和系统配置。

## 从源码构建 Windows 采集端

使用 Go 1.24 或更新版本，在 Windows 进入 `windows-agent` 目录执行：

```powershell
$env:GO111MODULE = 'off'
go test -v
go build -trimpath -ldflags="-s -w -H windowsgui" -o LanPCMonitor.exe .
```

版本标签会触发 GitHub Actions，在 Windows 上运行单元测试、原生窗口与离线补传检查，再构建并发布两端安装包。
