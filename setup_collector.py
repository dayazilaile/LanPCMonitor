"""Windows settings dialog and process launcher for the LanPCMonitor collector."""
import base64
import ctypes
from ctypes import wintypes
import json
import os
from pathlib import Path
import secrets
import runpy
import subprocess
import sys
import tempfile
import time
import traceback
try:
    import tkinter as tk
    from tkinter import messagebox, ttk
    TK_IMPORT_ERROR = None
except ImportError as error:
    tk = None
    TK_IMPORT_ERROR = error
from urllib.request import ProxyHandler, Request, build_opener
import webbrowser
import queue

from windows_tray import WindowsTray

FROZEN = getattr(sys, 'frozen', False)
ROOT = Path(sys.executable).resolve().parent if FROZEN else Path(__file__).resolve().parent
BUNDLE = Path(getattr(sys, '_MEIPASS', ROOT))
VERSION_PATH = BUNDLE / 'VERSION'
APP_VERSION = VERSION_PATH.read_text(encoding='utf-8').strip() if VERSION_PATH.is_file() else 'source'


class DataBlob(ctypes.Structure):
    _fields_ = [('size', wintypes.DWORD), ('data', ctypes.POINTER(ctypes.c_ubyte))]


def crypt_bytes(value, decrypt=False):
    """DPAPI encrypts credentials for the currently logged-in Windows account."""
    if sys.platform != 'win32':
        raise OSError('保存配置需要 Windows 的用户加密服务。')
    crypt32 = ctypes.WinDLL('crypt32', use_last_error=True)
    kernel32 = ctypes.WinDLL('kernel32', use_last_error=True)
    blob_pointer = ctypes.POINTER(DataBlob)
    crypt32.CryptProtectData.argtypes = [blob_pointer, wintypes.LPCWSTR, blob_pointer,
                                        ctypes.c_void_p, ctypes.c_void_p, wintypes.DWORD, blob_pointer]
    crypt32.CryptUnprotectData.argtypes = [blob_pointer, ctypes.c_void_p, blob_pointer,
                                          ctypes.c_void_p, ctypes.c_void_p, wintypes.DWORD, blob_pointer]
    crypt32.CryptProtectData.restype = wintypes.BOOL
    crypt32.CryptUnprotectData.restype = wintypes.BOOL
    kernel32.LocalFree.argtypes = [ctypes.c_void_p]
    kernel32.LocalFree.restype = ctypes.c_void_p
    buffer = (ctypes.c_ubyte * len(value)).from_buffer_copy(value)
    source = DataBlob(len(value), buffer)
    output = DataBlob()
    operation = crypt32.CryptUnprotectData if decrypt else crypt32.CryptProtectData
    # CRYPTPROTECT_UI_FORBIDDEN avoids OS prompts while the settings window is open.
    if not operation(ctypes.byref(source), None, None, None, None, 1, ctypes.byref(output)):
        raise ctypes.WinError(ctypes.get_last_error())
    try:
        return ctypes.string_at(output.data, output.size)
    finally:
        kernel32.LocalFree(ctypes.cast(output.data, ctypes.c_void_p))


def settings_directory():
    local = os.environ.get('LOCALAPPDATA')
    base = Path(local) if local else Path.home() / 'AppData' / 'Local'
    return base / 'LanPCMonitor'


def validate_settings(token, password, port, remote_enabled=True):
    if not token or not token.isascii() or any(ord(char) < 32 or ord(char) == 127 for char in token):
        raise ValueError('请输入上报令牌，使用可显示的英文、数字或 ASCII 符号。')
    if not password:
        raise ValueError('请输入看板登录密码。')
    try:
        number = int(port)
    except (TypeError, ValueError):
        raise ValueError('端口须为 1 到 65535 之间的整数。') from None
    if not 1 <= number <= 65535:
        raise ValueError('端口须为 1 到 65535 之间的整数。')
    if type(remote_enabled) is not bool:
        raise ValueError('远程功能开关无效。')
    return {'token': token, 'password': password, 'port': number, 'remote_enabled': remote_enabled}


def save_settings(path, settings):
    credentials = json.dumps({'token': settings['token'], 'password': settings['password']}).encode()
    encrypted = base64.b64encode(crypt_bytes(credentials)).decode('ascii')
    content = json.dumps({'version': 1, 'port': settings['port'], 'credentials': encrypted,
                          'remote_enabled': settings.get('remote_enabled', True)}, indent=2)
    path.parent.mkdir(parents=True, exist_ok=True)
    temporary = None
    try:
        with tempfile.NamedTemporaryFile('w', encoding='utf-8', dir=path.parent,
                                         prefix='.collector-', delete=False) as output:
            temporary = Path(output.name)
            output.write(content)
            output.flush()
            os.fsync(output.fileno())
        os.replace(temporary, path)
    finally:
        if temporary and temporary.exists():
            temporary.unlink()


def load_settings(path):
    data = json.loads(path.read_text(encoding='utf-8'))
    if data.get('version') != 1:
        raise ValueError('配置文件版本无效。')
    credentials = crypt_bytes(base64.b64decode(data['credentials'], validate=True), decrypt=True)
    secrets_data = json.loads(credentials)
    return validate_settings(secrets_data['token'], secrets_data['password'], data['port'], data.get('remote_enabled', True))


class CollectorWindow:
    def __init__(self, root, project_dir=ROOT, config_path=None):
        self.root = root
        self.project_dir = Path(project_dir)
        self.asset_dir = BUNDLE if FROZEN else self.project_dir
        self.config_path = config_path or settings_directory() / 'collector-settings.json'
        self.log_path = self.project_dir / 'collector.log'
        self.process = None
        self.log = None
        self.ready = False
        self.stopping = False
        self.closing = False
        self.deadline = 0
        self.port = 3000
        self.auth = b''
        self.opener = build_opener(ProxyHandler({}))
        self.token = tk.StringVar(value=os.getenv('MONITOR_TOKEN', ''))
        self.password = tk.StringVar(value=os.getenv('MONITOR_PASSWORD', ''))
        self.port_text = tk.StringVar(value='3000')
        self.visible = tk.BooleanVar(value=False)
        self.remote_enabled = tk.BooleanVar(value=True)
        self.status = tk.StringVar(value='填写配置后，点击“保存并启动”。')
        root.title(f'LanPCMonitor v{APP_VERSION} · 电脑状态监控')
        root.minsize(570, 445)
        root.protocol('WM_DELETE_WINDOW', self.close)
        self.tray = WindowsTray("LanPCMonitor · 控制端")
        self.root.bind("<Unmap>", self.on_minimize)
        self.root.bind("<Destroy>", lambda event: self.tray.close() if event.widget == self.root else None)
        self.build_form()
        self.root.after(250, self.poll_tray)
        if self.config_path.exists():
            try:
                settings = load_settings(self.config_path)
                self.token.set(settings['token'])
                self.password.set(settings['password'])
                self.port_text.set(str(settings['port']))
                self.remote_enabled.set(settings['remote_enabled'])
                self.status.set('已读取保存的配置，点击“保存并启动”即可运行。')
            except (OSError, ValueError, KeyError, TypeError):
                self.status.set('原配置读取失败，请重新填写。成功保存后会更新配置文件。')

    def build_form(self):
        frame = ttk.Frame(self.root, padding=24)
        frame.pack(fill='both', expand=True)
        frame.columnconfigure(1, weight=1)
        ttk.Label(frame, text='电脑状态监控 · 看板设置', font=('Microsoft YaHei UI', 17, 'bold')).grid(
            row=0, column=0, columnspan=3, sticky='w', pady=(0, 10))
        ttk.Label(frame, text='设置完成后自动打开浏览器。看板用户名为 admin。').grid(
            row=1, column=0, columnspan=3, sticky='w', pady=(0, 18))
        ttk.Label(frame, text='上报令牌').grid(row=2, column=0, sticky='w', padx=(0, 16))
        self.token_entry = ttk.Entry(frame, textvariable=self.token, show='*')
        self.token_entry.grid(row=2, column=1, sticky='ew', pady=7)
        self.generate_button = ttk.Button(frame, text='随机生成', command=lambda: self.token.set(secrets.token_urlsafe(32)))
        self.generate_button.grid(row=2, column=2, padx=(10, 0))
        ttk.Label(frame, text='采集端需要填写与这里相同的令牌。', foreground='#666666').grid(
            row=3, column=1, columnspan=2, sticky='w')
        ttk.Label(frame, text='看板密码').grid(row=4, column=0, sticky='w', padx=(0, 16))
        self.password_entry = ttk.Entry(frame, textvariable=self.password, show='*')
        self.password_entry.grid(row=4, column=1, columnspan=2, sticky='ew', pady=7)
        ttk.Label(frame, text='看板与网页协助端口').grid(row=5, column=0, sticky='w', padx=(0, 16))
        self.port_entry = ttk.Entry(frame, textvariable=self.port_text, width=10)
        self.port_entry.grid(row=5, column=1, sticky='w', pady=7)
        ttk.Checkbutton(frame, text='显示令牌和密码', variable=self.visible, command=self.show_secrets).grid(
            row=6, column=1, columnspan=2, sticky='w', pady=7)
        self.remote_checkbox = ttk.Checkbutton(frame, text='允许网页远程协助与局域网唤醒', variable=self.remote_enabled)
        self.remote_checkbox.grid(row=7, column=1, columnspan=2, sticky='w', pady=7)
        ttk.Label(frame, textvariable=self.status, wraplength=510).grid(
            row=8, column=0, columnspan=3, sticky='w', pady=(12, 16))
        buttons = ttk.Frame(frame)
        buttons.grid(row=9, column=0, columnspan=3, sticky='w')
        self.start_button = ttk.Button(buttons, text='保存并启动', command=self.start)
        self.start_button.pack(side='left', padx=(0, 10))
        self.stop_button = ttk.Button(buttons, text='停止服务', state='disabled', command=self.stop)
        self.stop_button.pack(side='left', padx=(0, 10))
        self.open_button = ttk.Button(buttons, text='打开看板', state='disabled', command=self.open_dashboard)
        self.open_button.pack(side='left')
        ttk.Button(buttons, text='退出控制端', command=self.request_exit).pack(side='left', padx=(10, 0))
        ttk.Label(frame, text='配置保存在当前用户目录。关闭或最小化窗口可收起到托盘，右键托盘图标可退出。',
                  foreground='#666666', wraplength=510).grid(row=10, column=0, columnspan=3, sticky='w', pady=(18, 0))
        self.entries = [self.token_entry, self.password_entry, self.port_entry, self.generate_button, self.remote_checkbox]

    def show_secrets(self):
        mask = '' if self.visible.get() else '*'
        self.token_entry.configure(show=mask)
        self.password_entry.configure(show=mask)

    def start(self):
        if self.process is not None:
            return
        try:
            settings = validate_settings(self.token.get(), self.password.get(), self.port_text.get(), self.remote_enabled.get())
            if not (self.asset_dir / 'server.py').is_file() or not (self.asset_dir / 'dashboard.html').is_file():
                raise ValueError('请把启动脚本放在 server.py 和 dashboard.html 所在的文件夹。')
            self.page = (self.asset_dir / 'dashboard.html').read_bytes()
            save_settings(self.config_path, settings)
            environment = os.environ.copy()
            environment.update(MONITOR_TOKEN=settings['token'], MONITOR_PASSWORD=settings['password'],
                               PYTHONIOENCODING='utf-8', PYTHONUNBUFFERED='1')
            self.log = self.log_path.open('a', encoding='utf-8')
            self.log.write('\n--- Collector starting ---\n')
            self.log.flush()
            executable = Path(sys.executable)
            if executable.name.lower() == 'pythonw.exe':
                executable = executable.with_name('python.exe')
            command = [str(executable), str(self.asset_dir / 'server.py')]
            if FROZEN:
                command = [str(executable), '--run-server', '--db', str(self.project_dir / 'devices.sqlite3')]
            command.extend(['--host', '0.0.0.0', '--port', str(settings['port'])])
            if not settings['remote_enabled']:
                command.append('--disable-remote')
            self.process = subprocess.Popen(
                command,
                cwd=self.project_dir, env=environment, stdin=subprocess.DEVNULL,
                stdout=self.log, stderr=subprocess.STDOUT,
                creationflags=subprocess.CREATE_NO_WINDOW if sys.platform == 'win32' else 0)
        except (OSError, ValueError) as error:
            if self.log:
                self.log.close()
                self.log = None
            messagebox.showerror('启动失败', str(error), parent=self.root)
            return
        self.port = settings['port']
        self.auth = b'Basic ' + base64.b64encode(('admin:' + settings['password']).encode())
        self.ready = False
        self.stopping = False
        self.deadline = time.monotonic() + 10
        self.start_button.configure(state='disabled')
        self.stop_button.configure(state='normal')
        for entry in self.entries:
            entry.configure(state='disabled')
        self.status.set('配置已保存，正在启动看板…')
        self.root.after(150, self.poll)

    def poll(self):
        if self.process is None:
            return
        code = self.process.poll()
        if code is not None:
            self.process = None
            if self.log:
                self.log.close()
                self.log = None
            self.start_button.configure(state='normal')
            self.stop_button.configure(state='disabled')
            self.open_button.configure(state='disabled')
            for entry in self.entries:
                entry.configure(state='normal')
            if self.stopping:
                self.status.set('服务已停止，配置已保留。')
            else:
                self.status.set(f'服务已退出（代码 {code}）。请检查端口占用或日志文件。')
                messagebox.showerror('服务已退出', f'服务启动失败或意外退出。\n可检查端口是否占用。\n日志文件\n{self.log_path}', parent=self.root)
            if self.closing:
                self.destroy()
            return
        if self.stopping:
            if time.monotonic() > self.deadline:
                self.process.kill()
        elif not self.ready:
            request = Request(f'http://127.0.0.1:{self.port}/',
                              headers={'Authorization': self.auth.decode('ascii')})
            try:
                with self.opener.open(request, timeout=0.2) as response:
                    self.ready = response.read(len(self.page) + 1) == self.page
            except (OSError, ValueError):
                pass
            if self.ready:
                self.status.set(f'运行中 · http://127.0.0.1:{self.port} · 用户名 admin')
                self.open_button.configure(state='normal')
                self.open_dashboard()
            elif time.monotonic() > self.deadline:
                self.status.set(f'服务仍在运行，可检查日志\n{self.log_path}')
        self.root.after(250, self.poll)

    def open_dashboard(self):
        webbrowser.open(f'http://127.0.0.1:{self.port}')

    def stop(self):
        if self.process is not None and not self.stopping:
            self.stopping = True
            self.deadline = time.monotonic() + 3
            self.status.set('正在停止服务…')
            self.stop_button.configure(state='disabled')
            self.open_button.configure(state='disabled')
            self.process.terminate()

    def restore(self):
        self.root.deiconify()
        self.root.lift()

    def hide(self):
        if self.tray.available:
            self.root.withdraw()
        else:
            self.root.deiconify()
            self.status.set("托盘暂不可用，请保留设置窗口或使用最小化。")

    def on_minimize(self, event):
        if event.widget == self.root and self.root.state() == "iconic" and self.tray.available:
            self.root.after_idle(self.hide)

    def poll_tray(self):
        try:
            while True:
                command = self.tray.commands.get_nowait()
                if command == 1:
                    self.restore()
                elif command == 2:
                    if self.ready and self.process is not None:
                        self.open_dashboard()
                elif command == 3:
                    self.restore()
                    self.request_exit()
                    if self.process is None:
                        return
        except queue.Empty:
            pass
        self.root.after(250, self.poll_tray)

    def destroy(self):
        self.tray.close()
        self.root.destroy()

    def close(self):
        if self.process is not None and self.tray.available:
            self.hide()
        else:
            self.request_exit()

    def request_exit(self):
        if self.process is not None:
            if not messagebox.askyesno('关闭看板', '关闭设置窗口会停止看板服务，是否关闭？', parent=self.root):
                return
            self.closing = True
            self.stop()
        else:
            self.destroy()


def report_startup_error(error, error_trace=None):
    log_path = ROOT / 'collector-startup.log'
    details = error_trace or traceback.format_exc()
    try:
        log_path.parent.mkdir(parents=True, exist_ok=True)
        with log_path.open('a', encoding='utf-8') as output:
            output.write('\n--- Collector startup error ---\n' + details + '\n')
    except OSError:
        log_path = None
    message = f'LanPCMonitor v{APP_VERSION} 启动失败\n\n{type(error).__name__}\n{error}'
    if log_path:
        message += f'\n\n详细日志\n{log_path}'
    if sys.platform == 'win32':
        user32 = ctypes.WinDLL('user32', use_last_error=True)
        user32.MessageBoxW.argtypes = [wintypes.HWND, wintypes.LPCWSTR, wintypes.LPCWSTR, wintypes.UINT]
        user32.MessageBoxW(None, message, 'LanPCMonitor 启动错误', 0x10)
    else:
        print(message, file=sys.stderr)


def main():
    if len(sys.argv) > 1 and sys.argv[1] == '--run-server':
        # Windowed Windows bundles have no standard streams. HTTP request logging needs stderr.
        if sys.stdout is None or sys.stderr is None:
            directory = ROOT
            output = (directory / 'collector.log').open('a', encoding='utf-8', buffering=1)
            sys.stdout = output
            sys.stderr = output
        for stream in (sys.stdout, sys.stderr):
            if hasattr(stream, 'reconfigure'):
                stream.reconfigure(encoding='utf-8', errors='backslashreplace')
        sys.argv = [str(BUNDLE / 'server.py'), *sys.argv[2:]]
        runpy.run_path(str(BUNDLE / 'server.py'), run_name='__main__')
        return
    if TK_IMPORT_ERROR is not None:
        raise RuntimeError('当前 Python 缺少 tkinter 窗口组件。请使用包含运行环境的独立版收集端。') from TK_IMPORT_ERROR
    root = tk.Tk()
    root.report_callback_exception = lambda kind, error, tb: report_startup_error(
        error, ''.join(traceback.format_exception(kind, error, tb)))
    if len(sys.argv) > 1 and sys.argv[1] == '--check-startup':
        root.withdraw()
        root.update()
        data = b'collector-packaging-check'
        if crypt_bytes(crypt_bytes(data), decrypt=True) != data:
            raise RuntimeError('Windows encryption self-test failed')
        root.destroy()
        return
    CollectorWindow(root)
    root.mainloop()


if __name__ == '__main__':
    server_mode = len(sys.argv) > 1 and sys.argv[1] == '--run-server'
    try:
        main()
    except Exception as error:
        if server_mode:
            traceback.print_exc()
        else:
            report_startup_error(error)
        sys.exit(1)
