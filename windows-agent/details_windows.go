package main

import (
	"context"
	_ "embed"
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

//go:embed inventory.ps1
var inventoryScript string

type memoryModule struct {
	Slot            string `json:"slot"`
	Bank            string `json:"bank"`
	Capacity        uint64 `json:"capacity"`
	Speed           uint32 `json:"speed"`
	ConfiguredSpeed uint32 `json:"configured_speed"`
	Type            string `json:"type"`
	Manufacturer    string `json:"manufacturer"`
	PartNumber      string `json:"part_number"`
	Serial          string `json:"serial"`
}
type processorDetails struct {
	Name                  string `json:"name"`
	Socket                string `json:"socket"`
	Cores                 uint32 `json:"cores"`
	Threads               uint32 `json:"threads"`
	MaxMHz                uint32 `json:"max_mhz"`
	L2KB                  uint32 `json:"l2_kb"`
	L3KB                  uint32 `json:"l3_kb"`
	VirtualizationEnabled *bool  `json:"virtualization_enabled,omitempty"`
}
type physicalDisk struct {
	Index      uint32 `json:"index"`
	Model      string `json:"model"`
	Serial     string `json:"serial"`
	Capacity   uint64 `json:"capacity"`
	Firmware   string `json:"firmware"`
	Interface  string `json:"interface"`
	MediaType  string `json:"media_type"`
	BusType    string `json:"bus_type"`
	Health     string `json:"health"`
	Status     string `json:"status"`
	Partitions uint32 `json:"partitions"`
}
type graphicsDetails struct {
	Name      string `json:"name"`
	Driver    string `json:"driver"`
	Width     uint32 `json:"width"`
	Height    uint32 `json:"height"`
	RefreshHz uint32 `json:"refresh_hz"`
}
type diskDetails struct {
	Path   string  `json:"path"`
	Label  string  `json:"label"`
	FSType string  `json:"fstype"`
	Total  uint64  `json:"total_bytes"`
	Free   uint64  `json:"free_bytes"`
	Used   float64 `json:"used_percent"`
}
type networkDetails struct {
	SpeedMbps     float64  `json:"speed_mbps"`
	Received      uint64   `json:"received_bytes"`
	Sent          uint64   `json:"sent_bytes"`
	ReceiveRate   *float64 `json:"receive_rate,omitempty"`
	SendRate      *float64 `json:"send_rate,omitempty"`
	ReceiveErrors uint64   `json:"receive_errors"`
	SendErrors    uint64   `json:"send_errors"`
	Name          string   `json:"name"`
	MAC           string   `json:"mac"`
	IPv4          []string `json:"ipv4"`
}
type deviceDetails struct {
	WakeEnabled       bool                 `json:"wake_enabled"`
	RDP               *rdpSettings         `json:"rdp,omitempty"`
	DiskActive        *float64             `json:"disk_active,omitempty"`
	DiskReadRate      *float64             `json:"disk_read_rate,omitempty"`
	DiskWriteRate     *float64             `json:"disk_write_rate,omitempty"`
	Applications      []applicationDetails `json:"applications,omitempty"`
	BoardManufacturer string               `json:"board_manufacturer"`
	BoardModel        string               `json:"board_model"`
	BIOSVersion       string               `json:"bios_version"`
	LoggedUser        string               `json:"logged_user"`
	Domain            string               `json:"domain"`
	MemorySlots       uint32               `json:"memory_slots"`
	MemoryModules     []memoryModule       `json:"memory_modules,omitempty"`
	Processors        []processorDetails   `json:"processors,omitempty"`
	PhysicalDisks     []physicalDisk       `json:"physical_disks,omitempty"`
	Graphics          []graphicsDetails    `json:"graphics,omitempty"`
	MemoryAvailable   uint64               `json:"memory_available"`
	CommitLimit       uint64               `json:"commit_limit"`
	CommitUsed        uint64               `json:"commit_used"`
	MemoryCached      uint64               `json:"memory_cached"`
	ProcessCount      uint32               `json:"process_count"`
	ThreadCount       uint32               `json:"thread_count"`
	HandleCount       uint32               `json:"handle_count"`
	CPUUsage          []float64            `json:"cpu_usage,omitempty"`
	CurrentMHz        uint32               `json:"current_mhz,omitempty"`
	Processes         []processDetails     `json:"processes,omitempty"`
	AssistEnabled     bool                 `json:"assist_enabled"`
	Hostname          string               `json:"hostname"`
	Manufacturer      string               `json:"manufacturer"`
	Model             string               `json:"model"`
	Serial            string               `json:"serial"`
	Architecture      string               `json:"architecture"`
	CPUModel          string               `json:"cpu_model"`
	Cores             uint32               `json:"cpu_cores"`
	Threads           int                  `json:"cpu_threads"`
	CPUMHz            float64              `json:"cpu_mhz"`
	MemoryTotal       uint64               `json:"memory_total"`
	MemoryUsed        uint64               `json:"memory_used"`
	Uptime            float64              `json:"uptime_seconds"`
	BootTime          float64              `json:"boot_time"`
	GPUs              []string             `json:"gpus"`
	Disks             []diskDetails        `json:"disks"`
	Networks          []networkDetails     `json:"networks"`
	AgentVersion      string               `json:"agent_version"`
}
type inventory struct {
	BoardManufacturer string
	BoardModel        string
	BIOSVersion       string
	LoggedUser        string
	Domain            string
	MemorySlots       uint32
	MemoryModules     []memoryModule
	Processors        []processorDetails
	PhysicalDisks     []physicalDisk
	Graphics          []graphicsDetails
	Manufacturer      string
	Model             string
	Serial            string
	CPUModel          string
	Cores             uint32
	CPUMHz            float64
	GPUs              []string
	OS                string
}

func readInventory(parent context.Context) inventory {
	// Hardware inventory is queried once. Sampling continues if CIM is unavailable.
	ctx, cancel := context.WithTimeout(parent, 30*time.Second)
	defer cancel()

	command := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", "[Console]::OutputEncoding = [System.Text.Encoding]::UTF8; "+inventoryScript)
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
		BoardManufacturer: hardware.BoardManufacturer, BoardModel: hardware.BoardModel, BIOSVersion: hardware.BIOSVersion,
		LoggedUser: hardware.LoggedUser, Domain: hardware.Domain, MemorySlots: hardware.MemorySlots,
		MemoryModules: hardware.MemoryModules, Processors: hardware.Processors, PhysicalDisks: hardware.PhysicalDisks, Graphics: hardware.Graphics,
		MemoryAvailable: memory.AvailablePhysical, CommitLimit: memory.TotalPageFile, CommitUsed: memory.TotalPageFile - memory.AvailablePageFile,
		CPUUsage: record.CoreUsage,
		Hostname: hostname, Manufacturer: hardware.Manufacturer, Model: hardware.Model, Serial: hardware.Serial,
		Architecture: runtime.GOARCH, CPUModel: hardware.CPUModel, Cores: hardware.Cores, Threads: runtime.NumCPU(),
		CPUMHz: hardware.CPUMHz, MemoryTotal: memory.TotalPhysical, MemoryUsed: memory.TotalPhysical - memory.AvailablePhysical,
		Uptime: float64(uptime) / 1000, BootTime: record.SampledAt - float64(uptime)/1000,
		GPUs: hardware.GPUs, AgentVersion: "0.3.2", Disks: []diskDetails{}, Networks: []networkDetails{},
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
