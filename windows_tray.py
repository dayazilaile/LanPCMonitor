"""Small Windows notification-area icon, using the OS APIs without extra packages."""
import ctypes
from ctypes import wintypes
import queue
import sys
import threading
import uuid


class WindowsTray:
    def __init__(self, title):
        self.commands = queue.Queue()
        self.available = False
        self.error = ""
        self.window = None
        self.ready = threading.Event()
        self.title = title
        if sys.platform != "win32":
            self.ready.set()
            return
        self.thread = threading.Thread(target=self.run, daemon=True)
        self.thread.start()
        self.ready.wait(3)

    def close(self):
        if self.window:
            self.user.PostMessageW(self.window, 0x10, 0, 0)

    def run(self):
        try:
            self.run_windows()
        except Exception as error:
            self.error = str(error)
        finally:
            self.available = False
            self.ready.set()

    def run_windows(self):
        user = self.user = ctypes.WinDLL("user32", use_last_error=True)
        shell = ctypes.WinDLL("shell32", use_last_error=True)
        kernel = ctypes.WinDLL("kernel32", use_last_error=True)
        callback_type = ctypes.WINFUNCTYPE(ctypes.c_ssize_t, wintypes.HWND, wintypes.UINT,
                                          wintypes.WPARAM, wintypes.LPARAM)

        class WindowClass(ctypes.Structure):
            _fields_ = [
                ("style", wintypes.UINT), ("procedure", callback_type),
                ("class_extra", ctypes.c_int), ("window_extra", ctypes.c_int),
                ("instance", wintypes.HINSTANCE), ("icon", wintypes.HICON),
                ("cursor", wintypes.HANDLE), ("background", wintypes.HANDLE),
                ("menu", wintypes.LPCWSTR), ("name", wintypes.LPCWSTR),
            ]

        class NotifyIcon(ctypes.Structure):
            _fields_ = [
                ("size", wintypes.DWORD), ("window", wintypes.HWND), ("id", wintypes.UINT),
                ("flags", wintypes.UINT), ("callback", wintypes.UINT), ("icon", wintypes.HICON),
                ("tip", wintypes.WCHAR * 128), ("state", wintypes.DWORD), ("state_mask", wintypes.DWORD),
                ("info", wintypes.WCHAR * 256), ("timeout", wintypes.UINT),
                ("title", wintypes.WCHAR * 64), ("info_flags", wintypes.DWORD),
                ("guid", ctypes.c_byte * 16), ("balloon", wintypes.HICON),
            ]

        user.DefWindowProcW.argtypes = [wintypes.HWND, wintypes.UINT, wintypes.WPARAM, wintypes.LPARAM]
        user.DefWindowProcW.restype = ctypes.c_ssize_t
        user.CreateWindowExW.argtypes = [wintypes.DWORD, wintypes.LPCWSTR, wintypes.LPCWSTR, wintypes.DWORD,
                                         ctypes.c_int, ctypes.c_int, ctypes.c_int, ctypes.c_int,
                                         wintypes.HWND, wintypes.HMENU, wintypes.HINSTANCE, ctypes.c_void_p]
        user.CreateWindowExW.restype = wintypes.HWND
        user.RegisterClassW.argtypes = [ctypes.POINTER(WindowClass)]
        user.RegisterClassW.restype = wintypes.ATOM
        user.UnregisterClassW.argtypes = [wintypes.LPCWSTR, wintypes.HINSTANCE]
        user.LoadIconW.argtypes = [wintypes.HINSTANCE, ctypes.c_void_p]
        user.LoadIconW.restype = wintypes.HICON
        user.PostMessageW.argtypes = [wintypes.HWND, wintypes.UINT, wintypes.WPARAM, wintypes.LPARAM]
        user.DestroyWindow.argtypes = [wintypes.HWND]
        user.GetMessageW.argtypes = [ctypes.POINTER(wintypes.MSG), wintypes.HWND, wintypes.UINT, wintypes.UINT]
        user.TranslateMessage.argtypes = [ctypes.POINTER(wintypes.MSG)]
        user.DispatchMessageW.argtypes = [ctypes.POINTER(wintypes.MSG)]
        user.DispatchMessageW.restype = ctypes.c_ssize_t
        user.PostQuitMessage.argtypes = [ctypes.c_int]
        user.CreatePopupMenu.restype = wintypes.HMENU
        user.AppendMenuW.argtypes = [wintypes.HMENU, wintypes.UINT, ctypes.c_size_t, wintypes.LPCWSTR]
        user.DestroyMenu.argtypes = [wintypes.HMENU]
        user.GetCursorPos.argtypes = [ctypes.POINTER(wintypes.POINT)]
        user.SetForegroundWindow.argtypes = [wintypes.HWND]
        user.TrackPopupMenu.argtypes = [wintypes.HMENU, wintypes.UINT, ctypes.c_int, ctypes.c_int,
                                        ctypes.c_int, wintypes.HWND, ctypes.c_void_p]
        user.TrackPopupMenu.restype = wintypes.UINT
        shell.Shell_NotifyIconW.argtypes = [wintypes.DWORD, ctypes.POINTER(NotifyIcon)]
        kernel.GetModuleHandleW.argtypes = [wintypes.LPCWSTR]
        kernel.GetModuleHandleW.restype = wintypes.HMODULE
        icon = NotifyIcon()

        def popup(window):
            menu = user.CreatePopupMenu()
            try:
                for item, label in ((1, "打开控制端"), (2, "打开网页看板"), (3, "退出控制端")):
                    user.AppendMenuW(menu, 0, item, label)
                point = wintypes.POINT()
                user.GetCursorPos(ctypes.byref(point))
                user.SetForegroundWindow(window)
                command = user.TrackPopupMenu(menu, 0x102, point.x, point.y, 0, window, None)
                if command:
                    self.commands.put(command)
            finally:
                user.DestroyMenu(menu)

        @callback_type
        def procedure(window, event, wparam, lparam):
            if event == 0x8001:
                if lparam == 0x203:
                    self.commands.put(1)
                elif lparam == 0x205:
                    popup(window)
                return 0
            if event == 0x10:
                user.DestroyWindow(window)
                return 0
            if event == 2:
                shell.Shell_NotifyIconW(2, ctypes.byref(icon))
                user.PostQuitMessage(0)
                return 0
            if event == taskbar_created:
                self.available = bool(shell.Shell_NotifyIconW(0, ctypes.byref(icon)))
                return 0
            return user.DefWindowProcW(window, event, wparam, lparam)

        user.RegisterWindowMessageW.argtypes = [wintypes.LPCWSTR]
        user.RegisterWindowMessageW.restype = wintypes.UINT
        taskbar_created = user.RegisterWindowMessageW("TaskbarCreated")
        instance = kernel.GetModuleHandleW(None)
        class_name = "LanPCMonitorTray" + uuid.uuid4().hex
        window_class = WindowClass(procedure=procedure, instance=instance, name=class_name)
        if not user.RegisterClassW(ctypes.byref(window_class)):
            raise ctypes.WinError(ctypes.get_last_error())
        window = None
        try:
            window = user.CreateWindowExW(0, class_name, self.title, 0, 0, 0, 0, 0, None, None, instance, None)
            if not window:
                raise ctypes.WinError(ctypes.get_last_error())
            icon.size = ctypes.sizeof(icon)
            icon.window = window
            icon.id, icon.flags, icon.callback = 1, 7, 0x8001
            icon.icon = user.LoadIconW(None, ctypes.c_void_p(32512))
            icon.tip = self.title[:127]
            self.window = window
            self.available = bool(shell.Shell_NotifyIconW(0, ctypes.byref(icon)))
            self.ready.set()
            msg = wintypes.MSG()
            while True:
                result = user.GetMessageW(ctypes.byref(msg), None, 0, 0)
                if result <= 0:
                    break
                user.TranslateMessage(ctypes.byref(msg))
                user.DispatchMessageW(ctypes.byref(msg))
        finally:
            if window:
                user.DestroyWindow(window)
            user.UnregisterClassW(class_name, instance)
            self.window = None
