package main

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

type diskDetails struct {
	Path   string  `json:"path"`
	Label  string  `json:"label"`
	FSType string  `json:"fstype"`
	Total  uint64  `json:"total_bytes"`
	Free   uint64  `json:"free_bytes"`
	Used   float64 `json:"used_percent"`
}
type networkDetails struct {
	Name string   `json:"name"`
	MAC  string   `json:"mac"`
	IPv4 []string `json:"ipv4"`
}
type deviceDetails struct {
	Hostname     string           `json:"hostname"`
	Manufacturer string           `json:"manufacturer"`
	Model        string           `json:"model"`
	Serial       string           `json:"serial"`
	Architecture string           `json:"architecture"`
	CPUModel     string           `json:"cpu_model"`
	Cores        uint32           `json:"cpu_cores"`
	Threads      int              `json:"cpu_threads"`
	CPUMHz       float64          `json:"cpu_mhz"`
	MemoryTotal  uint64           `json:"memory_total"`
	MemoryUsed   uint64           `json:"memory_used"`
	Uptime       float64          `json:"uptime_seconds"`
	BootTime     float64          `json:"boot_time"`
	GPUs         []string         `json:"gpus"`
	Disks        []diskDetails    `json:"disks"`
	Networks     []networkDetails `json:"networks"`
	AgentVersion string           `json:"agent_version"`
}
type inventory struct {
	Manufacturer string
	Model        string
	Serial       string
	CPUModel     string
	Cores        uint32
	CPUMHz       float64
	GPUs         []string
	OS           string
}

func readInventory(parent context.Context) inventory {
	// Hardware inventory is queried once. Sampling continues if CIM is unavailable.
	ctx, cancel := context.WithTimeout(parent, 20*time.Second)
	defer cancel()
	script := `$ErrorActionPreference='Stop'; $s=Get-CimInstance Win32_ComputerSystem; $b=Get-CimInstance Win32_BIOS; $c=@(Get-CimInstance Win32_Processor); $o=Get-CimInstance Win32_OperatingSystem; $g=@(Get-CimInstance Win32_VideoController | ForEach-Object { $_.Name }); [pscustomobject]@{Manufacturer=$s.Manufacturer;Model=$s.Model;Serial=$b.SerialNumber;CPUModel=($c.Name -join ', ');Cores=($c | Measure-Object NumberOfCores -Sum).Sum;CPUMHz=$c[0].MaxClockSpeed;GPUs=$g;OS=($o.Caption+' '+$o.Version)} | ConvertTo-Json -Compress`
	command := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", "[Console]::OutputEncoding = [System.Text.Encoding]::UTF8; "+script)
	command.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x08000000}
	data, err := command.Output()
	var result inventory
	if err == nil {
		json.Unmarshal([]byte(strings.TrimPrefix(string(data), "\ufeff")), &result)
	}
	if result.OS == "" {
		result.OS = "Windows"
	}
	return result
}

func enrich(record *sample, hardware inventory) {
	hostname, _ := os.Hostname()
	memory := memoryStatus{Length: uint32(unsafe.Sizeof(memoryStatus{}))}
	getMemory.Call(uintptr(unsafe.Pointer(&memory)))
	uptime, _, _ := kernel.NewProc("GetTickCount64").Call()
	record.OS = hardware.OS
	record.Details = &deviceDetails{
		Hostname: hostname, Manufacturer: hardware.Manufacturer, Model: hardware.Model, Serial: hardware.Serial,
		Architecture: runtime.GOARCH, CPUModel: hardware.CPUModel, Cores: hardware.Cores, Threads: runtime.NumCPU(),
		CPUMHz: hardware.CPUMHz, MemoryTotal: memory.TotalPhysical, MemoryUsed: memory.TotalPhysical - memory.AvailablePhysical,
		Uptime: float64(uptime) / 1000, BootTime: record.SampledAt - float64(uptime)/1000,
		GPUs: hardware.GPUs, AgentVersion: "0.2.1", Disks: []diskDetails{}, Networks: []networkDetails{},
	}
	if record.Details.GPUs == nil {
		record.Details.GPUs = []string{}
	}
	drives, _, _ := kernel.NewProc("GetLogicalDrives").Call()
	for letter := 0; letter < 26; letter++ {
		if drives&(1<<letter) == 0 {
			continue
		}
		path := string(rune('A'+letter)) + ":\\"
		root, _ := syscall.UTF16PtrFromString(path)
		driveType, _, _ := kernel.NewProc("GetDriveTypeW").Call(uintptr(unsafe.Pointer(root)))
		if driveType != 3 {
			continue
		}
		var total, free uint64
		ok, _, _ := getDisk.Call(uintptr(unsafe.Pointer(root)), 0, uintptr(unsafe.Pointer(&total)), uintptr(unsafe.Pointer(&free)))
		if ok == 0 || total == 0 || free > total {
			continue
		}
		var label, fs [256]uint16
		kernel.NewProc("GetVolumeInformationW").Call(uintptr(unsafe.Pointer(root)), uintptr(unsafe.Pointer(&label[0])), 256, 0, 0, 0, uintptr(unsafe.Pointer(&fs[0])), 256)
		record.Details.Disks = append(record.Details.Disks, diskDetails{Path: path, Label: syscall.UTF16ToString(label[:]), FSType: syscall.UTF16ToString(fs[:]), Total: total, Free: free, Used: 100 * float64(total-free) / float64(total)})
	}
	interfaces, _ := net.Interfaces()
	for _, nic := range interfaces {
		if nic.Flags&net.FlagUp == 0 || nic.Flags&net.FlagLoopback != 0 {
			continue
		}
		addresses, _ := nic.Addrs()
		item := networkDetails{Name: nic.Name, MAC: nic.HardwareAddr.String(), IPv4: []string{}}
		for _, address := range addresses {
			ip, _, err := net.ParseCIDR(address.String())
			if err == nil && ip.To4() != nil {
				item.IPv4 = append(item.IPv4, ip.String())
			}
		}
		if len(item.IPv4) != 0 {
			record.Details.Networks = append(record.Details.Networks, item)
		}
	}
}
