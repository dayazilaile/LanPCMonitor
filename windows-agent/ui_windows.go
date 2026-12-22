package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

var (
	taskbarCreated uint32
	user32         = syscall.NewLazyDLL("user32.dll")
	shell32        = syscall.NewLazyDLL("shell32.dll")
	app            *agentWindow
)

const (
	wmTray        = 0x8001
	wmStatus      = 0x8002
	wmStopped     = 0x8003
	wmConsent     = 0x8004
	wmRemoteState = 0x8005
	saveID        = 101
	installID     = 102
	pauseID       = 103
)

type point struct{ X, Y int32 }
type message struct {
	Window         uintptr
	Message        uint32
	WParam, LParam uintptr
	Time           uint32
	Point          point
	Private        uint32
}
type windowClass struct {
	Size, Style                        uint32
	Procedure                          uintptr
	ClassExtra, WindowExtra            int32
	Instance, Icon, Cursor, Background uintptr
	Menu, Name                         *uint16
	SmallIcon                          uintptr
}
type notifyIcon struct {
	Size                uint32
	Window              uintptr
	ID, Flags, Callback uint32
	Icon                uintptr
	Tip                 [128]uint16
	State, Mask         uint32
	Info                [256]uint16
	Version             uint32
	Title               [64]uint16
	InfoFlags           uint32
	GUID                [16]byte
	BalloonIcon         uintptr
}
type consentRequest struct{ answer chan bool }
type agentWindow struct {
	wakeCheckbox                                                                                    uintptr
	assistCheckbox                                                                                  uintptr
	consentRequests                                                                                 chan consentRequest
	remoteStop                                                                                      chan struct{}
	window, serverField, tokenField, nameField, statusField, saveButton, installButton, pauseButton uintptr
	dataDir                                                                                         string
	config                                                                                          config
	icon                                                                                            notifyIcon
	hasTray                                                                                         bool
	cancel                                                                                          context.CancelFunc
	done                                                                                            chan struct{}
	statusMutex                                                                                     sync.Mutex
	statusText                                                                                      string
}

func wide(value string) *uint16 {
	result, _ := syscall.UTF16PtrFromString(value)
	return result
}
func showError(text string) {
	user32.NewProc("MessageBoxW").Call(0, uintptr(unsafe.Pointer(wide(text))), uintptr(unsafe.Pointer(wide("LanPCMonitor"))), 0x10)
}
func windowText(window uintptr) string {
	length, _, _ := user32.NewProc("GetWindowTextLengthW").Call(window)
	buffer := make([]uint16, length+1)
	user32.NewProc("GetWindowTextW").Call(window, uintptr(unsafe.Pointer(&buffer[0])), uintptr(len(buffer)))
	return syscall.UTF16ToString(buffer)
}
func setText(window uintptr, text string) {
	user32.NewProc("SetWindowTextW").Call(window, uintptr(unsafe.Pointer(wide(text))))
}
func (a *agentWindow) postStatus(text string) {
	if agentLogger != nil {
		agentLogger.Print(text)
	}
	a.statusMutex.Lock()
	a.statusText = text
	a.statusMutex.Unlock()
	user32.NewProc("PostMessageW").Call(a.window, wmStatus, 0, 0)
}
func (a *agentWindow) show() {
	user32.NewProc("ShowWindow").Call(a.window, 9)
	user32.NewProc("SetForegroundWindow").Call(a.window)
}
func (a *agentWindow) tray() bool {
	if a.hasTray {
		return true
	}
	a.icon = notifyIcon{Window: a.window, ID: 1, Flags: 1 | 2 | 4, Callback: wmTray}
	a.icon.Size = uint32(unsafe.Sizeof(a.icon))
	a.icon.Icon, _, _ = user32.NewProc("LoadIconW").Call(0, 32512)
	copy(a.icon.Tip[:], syscall.StringToUTF16("LanPCMonitor · 电脑状态采集"))
	ok, _, _ := shell32.NewProc("Shell_NotifyIconW").Call(0, uintptr(unsafe.Pointer(&a.icon)))
	a.hasTray = ok != 0
	return a.hasTray
}
func (a *agentWindow) hide() {
	if a.tray() {
		user32.NewProc("ShowWindow").Call(a.window, 0)
	} else {
		showError("暂时无法创建托盘图标，请保持设置窗口开启。")
	}
}
func (a *agentWindow) controls(running bool) {
	for _, control := range []uintptr{a.serverField, a.tokenField, a.nameField, a.saveButton, a.installButton, a.assistCheckbox, a.wakeCheckbox} {
		enabled := uintptr(1)
		if running {
			enabled = 0
		}
		user32.NewProc("EnableWindow").Call(control, enabled)
	}
	enabled := uintptr(0)
	if running {
		enabled = 1
	}
	user32.NewProc("EnableWindow").Call(a.pauseButton, enabled)
}
func (a *agentWindow) start() {
	ctx, cancel := context.WithCancel(context.Background())
	a.cancel = cancel
	a.done = make(chan struct{})
	a.controls(true)
	setText(a.statusField, "正在采集。关闭或最小化窗口将收起到右下角托盘。")
	go func() {
		defer close(a.done)
		var remote sync.WaitGroup
		if a.config.AllowAssist {
			remote.Add(1)
			go func() {
				defer remote.Done()
				runAssistance(ctx, a.config, a.postStatus, a.consent, a.remoteStop, func(active bool) {
					value := uintptr(0)
					if active {
						value = 1
					}
					user32.NewProc("PostMessageW").Call(a.window, wmRemoteState, value, 0)
				})
			}()
		}
		collectAndUpload(ctx, a.config, a.dataDir, a.postStatus)
		cancel()
		remote.Wait()
		user32.NewProc("PostMessageW").Call(a.window, wmStopped, 0, 0)
	}()
}
func (a *agentWindow) save(install bool) {
	c := a.config
	c.Server = windowText(a.serverField)
	c.Token = windowText(a.tokenField)
	c.Name = windowText(a.nameField)
	checked, _, _ := user32.NewProc("SendMessageW").Call(a.assistCheckbox, 0xf0, 0, 0)
	c.AllowAssist = checked == 1
	wake, _, _ := user32.NewProc("SendMessageW").Call(a.wakeCheckbox, 0xf0, 0, 0)
	c.AllowWake = wake == 1
	if c.AllowAssist && c.AssistKey == "" {
		var key [32]byte
		if _, err := rand.Read(key[:]); err != nil {
			showError(err.Error())
			return
		}
		c.AssistKey = hex.EncodeToString(key[:])
	}
	if err := validate(&c); err != nil {
		showError(err.Error())
		return
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err == nil {
		err = saveConfiguration(filepath.Join(a.dataDir, "config.json"), data)
	}
	if err == nil && install {
		err = a.install()
	}
	if err != nil {
		showError(err.Error())
		return
	}
	a.config = c
	setText(a.serverField, c.Server)
	a.start()
	a.hide()
}
func saveConfiguration(path string, data []byte) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".settings-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(data)
	syncErr := file.Sync()
	closeErr := file.Close()
	if err := errors.Join(writeErr, syncErr, closeErr); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

func (a *agentWindow) install() error {
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	target := filepath.Join(a.dataDir, "LanPCMonitor.exe")
	source, err := filepath.Abs(executable)
	if err != nil {
		return err
	}
	if !strings.EqualFold(source, target) {
		input, err := os.Open(source)
		if err != nil {
			return err
		}
		defer input.Close()
		output, err := os.CreateTemp(a.dataDir, ".agent-update-*.tmp")
		if err != nil {
			return fmt.Errorf("请先从托盘退出旧版本再安装：%w", err)
		}
		defer os.Remove(output.Name())
		_, copyErr := io.Copy(output, input)
		syncErr := output.Sync()
		closeErr := output.Close()
		if err := errors.Join(copyErr, syncErr, closeErr); err != nil {
			return err
		}
		if err := os.Rename(output.Name(), target); err != nil {
			return fmt.Errorf("请先从托盘退出旧版本再安装：%w", err)
		}
	}
	// HKCU Run starts in the interactive user's session, where the tray is visible.
	command := exec.Command("reg.exe", "ADD", `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`,
		"/v", "LanPCMonitor", "/t", "REG_SZ", "/d", `"`+target+`" -background -data "`+a.dataDir+`"`, "/f")
	command.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x08000000}
	if err := command.Run(); err != nil {
		return fmt.Errorf("设置当前用户登录自启失败：%w", err)
	}
	return nil
}
func (a *agentWindow) consent(ctx context.Context) bool {
	request := consentRequest{answer: make(chan bool, 1)}
	select {
	case a.consentRequests <- request:
	case <-ctx.Done():
		return false
	}
	user32.NewProc("PostMessageW").Call(a.window, wmConsent, 0, 0)
	select {
	case answer := <-request.answer:
		return answer
	case <-ctx.Done():
		return false
	}
}

func (a *agentWindow) popup() {
	menu, _, _ := user32.NewProc("CreatePopupMenu").Call()
	defer user32.NewProc("DestroyMenu").Call(menu)
	for _, item := range []struct {
		id   uintptr
		text string
	}{
		{201, "打开采集端设置"}, {202, "打开控制端网页"}, {204, "结束远程协助"}, {203, "退出采集端"},
	} {
		user32.NewProc("AppendMenuW").Call(menu, 0, item.id, uintptr(unsafe.Pointer(wide(item.text))))
	}
	var cursor point
	user32.NewProc("GetCursorPos").Call(uintptr(unsafe.Pointer(&cursor)))
	user32.NewProc("SetForegroundWindow").Call(a.window)
	selected, _, _ := user32.NewProc("TrackPopupMenu").Call(menu, 0x100|0x2, uintptr(cursor.X), uintptr(cursor.Y), 0, a.window, 0)
	switch selected {
	case 201:
		a.show()
	case 202:
		shell32.NewProc("ShellExecuteW").Call(a.window, uintptr(unsafe.Pointer(wide("open"))),
			uintptr(unsafe.Pointer(wide(a.config.Server))), 0, 0, 1)
	case 204:
		select {
		case a.remoteStop <- struct{}{}:
		default:
		}
	case 203:
		if a.cancel != nil {
			a.cancel()
		}
		user32.NewProc("DestroyWindow").Call(a.window)
	}
}
func windowProcedure(window uintptr, event uint32, wparam, lparam uintptr) uintptr {
	if app != nil {
		if taskbarCreated != 0 && event == taskbarCreated {
			app.hasTray = false
			app.tray()
			return 0
		}
		switch event {
		case 0x10: // WM_CLOSE
			app.hide()
			return 0
		case 0x112: // WM_SYSCOMMAND
			if wparam&0xfff0 == 0xf020 {
				app.hide()
				return 0
			}
		case 0x111:
			switch wparam & 0xffff {
			case saveID:
				app.save(false)
			case installID:
				app.save(true)
			case 105:
				openRDPSettings(window)
			case pauseID:
				if app.cancel != nil {
					app.cancel()
					setText(app.statusField, "正在暂停…")
					user32.NewProc("EnableWindow").Call(app.pauseButton, 0)
				}
			}
			return 0
		case wmTray:
			switch lparam {
			case 0x203:
				app.show()
			case 0x205:
				app.popup()
			}
			return 0
		case wmStatus:
			app.statusMutex.Lock()
			setText(app.statusField, app.statusText)
			app.statusMutex.Unlock()
			return 0
		case wmConsent:
			select {
			case request := <-app.consentRequests:
				answer, _, _ := user32.NewProc("MessageBoxW").Call(window,
					uintptr(unsafe.Pointer(wide("主控端请求查看并操作本机桌面。\n允许后可以从右下角托盘随时结束。\n\n是否允许本次远程协助？"))),
					uintptr(unsafe.Pointer(wide("LanPCMonitor · 远程协助确认"))), 0x50124)
				request.answer <- answer == 6
			default:
			}
			return 0
		case wmRemoteState:
			title := "LanPCMonitor · 电脑状态采集"
			if wparam == 1 {
				title = "LanPCMonitor · 远程协助中（右键可结束）"
			}
			for index := range app.icon.Tip {
				app.icon.Tip[index] = 0
			}
			copy(app.icon.Tip[:], syscall.StringToUTF16(title))
			if app.hasTray {
				shell32.NewProc("Shell_NotifyIconW").Call(1, uintptr(unsafe.Pointer(&app.icon)))
			}
			setText(app.window, title)
			return 0
		case wmStopped:
			app.cancel = nil
			app.controls(false)
			setText(app.statusField, "采集已暂停，可修改配置。")
			return 0
		case 2: // WM_DESTROY
			if app.hasTray {
				shell32.NewProc("Shell_NotifyIconW").Call(2, uintptr(unsafe.Pointer(&app.icon)))
			}
			user32.NewProc("PostQuitMessage").Call(0)
			return 0
		}
	}
	value, _, _ := user32.NewProc("DefWindowProcW").Call(window, uintptr(event), wparam, lparam)
	return value
}
func (a *agentWindow) child(class, text string, style uintptr, x, y, width, height int, id uintptr) uintptr {
	window, _, _ := user32.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(wide(class))),
		uintptr(unsafe.Pointer(wide(text))), 0x40000000|0x10000000|style,
		uintptr(x), uintptr(y), uintptr(width), uintptr(height), a.window, id, 0, 0)
	font, _, _ := syscall.NewLazyDLL("gdi32.dll").NewProc("GetStockObject").Call(17)
	user32.NewProc("SendMessageW").Call(window, 0x30, font, 1)
	return window
}
func runApplication() error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	dataDir := flag.String("data", filepath.Join(os.Getenv("LOCALAPPDATA"), "DeviceMonitor"), "data directory")
	configure := flag.Bool("configure", false, "open settings")
	background := flag.Bool("background", false, "start in tray")
	install := flag.Bool("install", false, "open installer")
	check := flag.Bool("check-startup", false, "validate native window creation")
	flag.Parse()
	absolute, err := filepath.Abs(*dataDir)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(absolute, 0700); err != nil {
		return err
	}
	taskbarEvent, _, _ := user32.NewProc("RegisterWindowMessageW").Call(uintptr(unsafe.Pointer(wide("TaskbarCreated"))))
	taskbarCreated = uint32(taskbarEvent)
	className := wide("LanPCMonitorAgentWindow")
	mutex, _, code := kernel.NewProc("CreateMutexW").Call(0, 0, uintptr(unsafe.Pointer(wide("Local\\LanPCMonitorAgent"))))
	if mutex == 0 {
		return code
	}
	defer syscall.CloseHandle(syscall.Handle(mutex))
	if code == syscall.Errno(183) {
		existing, _, _ := user32.NewProc("FindWindowW").Call(uintptr(unsafe.Pointer(className)), 0)
		user32.NewProc("ShowWindow").Call(existing, 9)
		user32.NewProc("SetForegroundWindow").Call(existing)
		return nil
	}
	a := &agentWindow{dataDir: absolute, consentRequests: make(chan consentRequest, 1), remoteStop: make(chan struct{}, 1)}
	data, readErr := os.ReadFile(filepath.Join(absolute, "config.json"))
	if readErr == nil {
		if err := json.Unmarshal(data, &a.config); err != nil {
			return fmt.Errorf("配置读取失败：%w", err)
		}
	} else if !errors.Is(readErr, os.ErrNotExist) {
		return readErr
	}
	if a.config.ID == "" {
		hostname, _ := os.Hostname()
		a.config.ID = hostname
		a.config.Name = hostname
	}
	instance, _, _ := kernel.NewProc("GetModuleHandleW").Call(0)
	class := windowClass{Procedure: syscall.NewCallback(windowProcedure), Instance: instance, Name: className, Background: 6}
	class.Size = uint32(unsafe.Sizeof(class))
	class.Cursor, _, _ = user32.NewProc("LoadCursorW").Call(0, 32512)
	if value, _, err := user32.NewProc("RegisterClassExW").Call(uintptr(unsafe.Pointer(&class))); value == 0 {
		return err
	}
	app = a
	window, _, err := user32.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(wide("LanPCMonitor · 采集端设置"))), 0x00ca0000,
		200, 200, 620, 485, 0, 0, instance, 0)
	if window == 0 {
		return err
	}
	a.window = window
	a.child("STATIC", "主控地址，例如 192.168.1.20:3000", 0, 20, 20, 560, 22, 0)
	a.serverField = a.child("EDIT", a.config.Server, 0x00800000|0x80, 20, 45, 560, 26, 0)
	a.child("STATIC", "上报令牌（与控制端一致）", 0, 20, 83, 560, 22, 0)
	a.tokenField = a.child("EDIT", a.config.Token, 0x00800000|0x80|0x20, 20, 108, 560, 26, 0)
	a.child("STATIC", "设备显示名称", 0, 20, 146, 560, 22, 0)
	a.nameField = a.child("EDIT", a.config.Name, 0x00800000|0x80, 20, 171, 560, 26, 0)
	a.assistCheckbox = a.child("BUTTON", "启用网页远程协助（每次由本机确认）", 3, 20, 212, 560, 28, 104)
	if a.config.AllowAssist {
		user32.NewProc("SendMessageW").Call(a.assistCheckbox, 0xf1, 1, 0)
	}
	a.wakeCheckbox = a.child("BUTTON", "允许主控通过局域网唤醒此电脑", 3, 20, 246, 560, 25, 106)
	if a.config.AllowWake {
		user32.NewProc("SendMessageW").Call(a.wakeCheckbox, 0xf1, 1, 0)
	}
	a.child("BUTTON", "打开 Windows 远程桌面设置", 0, 20, 280, 260, 32, 105)
	a.child("STATIC", "网页协助使用主控地址中的端口。", 0, 295, 286, 285, 24, 0)
	a.saveButton = a.child("BUTTON", "保存并采集", 0, 20, 328, 150, 34, saveID)
	a.installButton = a.child("BUTTON", "安装并登录自启", 0, 180, 328, 200, 34, installID)
	a.pauseButton = a.child("BUTTON", "暂停 / 修改配置", 0, 390, 328, 190, 34, pauseID)
	a.statusField = a.child("STATIC", "运行后收起到右下角托盘。右键托盘图标可退出。", 0, 20, 377, 560, 65, 0)
	a.controls(false)
	if *check {
		if a.serverField == 0 || a.tokenField == 0 || a.nameField == 0 || a.installButton == 0 {
			return errors.New("native settings controls were not created")
		}
		user32.NewProc("DestroyWindow").Call(a.window)
		return nil
	}
	a.tray()
	valid := validate(&a.config) == nil
	if valid && !*configure && !*install {
		a.start()
	}
	if *configure || *install || !valid || !*background {
		a.show()
	}
	if valid && *background && !*configure && !*install {
		if a.hasTray {
			a.hide()
		} else {
			a.show()
		}
	}
	var msg message
	for {
		result, _, err := user32.NewProc("GetMessageW").Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(result) == -1 {
			return err
		}
		if result == 0 {
			break
		}
		user32.NewProc("TranslateMessage").Call(uintptr(unsafe.Pointer(&msg)))
		user32.NewProc("DispatchMessageW").Call(uintptr(unsafe.Pointer(&msg)))
	}
	if a.cancel != nil {
		a.cancel()
	}
	if a.done != nil {
		<-a.done
	}
	return nil
}
