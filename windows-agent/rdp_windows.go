package main

import (
	"fmt"
	"net"
	"strconv"
	"syscall"
	"time"
	"unsafe"
)

const terminalServer = `SYSTEM\CurrentControlSet\Control\Terminal Server`

type rdpSettings struct {
	Enabled   bool   `json:"enabled"`
	Port      uint32 `json:"port"`
	Listening bool   `json:"listening"`
}

func readDWORD(path, property string) (uint32, bool) {
	var key syscall.Handle
	err := syscall.RegOpenKeyEx(syscall.HKEY_LOCAL_MACHINE, wide(path), 0, syscall.KEY_QUERY_VALUE, &key)
	if err != nil {
		return 0, false
	}
	defer syscall.RegCloseKey(key)
	var value, kind uint32
	size := uint32(4)
	err = syscall.RegQueryValueEx(key, wide(property), nil, &kind, (*byte)(unsafe.Pointer(&value)), &size)
	return value, err == nil && kind == syscall.REG_DWORD && size == 4
}

func localRDP() *rdpSettings {
	deny, ok := readDWORD(terminalServer, "fDenyTSConnections")
	port, found := readDWORD(terminalServer+`\WinStations\RDP-Tcp`, "PortNumber")
	if !ok || !found || port == 0 || port > 65535 {
		return nil
	}
	settings := &rdpSettings{Enabled: deny == 0, Port: port}
	if settings.Enabled {
		connection, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(int(port))), 300*time.Millisecond)
		if err == nil {
			settings.Listening = true
			connection.Close()
		}
	}
	return settings
}

func openRDPSettings(window uintptr) {
	result, _, _ := shell32.NewProc("ShellExecuteW").Call(window, uintptr(unsafe.Pointer(wide("open"))),
		uintptr(unsafe.Pointer(wide("ms-settings:remotedesktop"))), 0, 0, 1)
	if result <= 32 {
		showError(fmt.Sprintf("无法打开 Windows 远程桌面设置（%d）。请从系统设置打开。", result))
	}
}
