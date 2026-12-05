package main

import (
	"net"
	"runtime"
	"sort"
	"syscall"
	"time"
	"unsafe"
)

type processorTime struct {
	Idle, Kernel, User, DPC, Interrupt uint64
	InterruptCount, Reserved           uint32
}

func processorTimes() []processorTime {
	count, _, _ := kernel.NewProc("GetActiveProcessorCount").Call(0xffff)
	if count == 0 || count > 1024 {
		return nil
	}
	records := make([]processorTime, count)
	var returned uint32
	status, _, _ := syscall.NewLazyDLL("ntdll.dll").NewProc("NtQuerySystemInformation").Call(
		8, uintptr(unsafe.Pointer(&records[0])), uintptr(len(records))*unsafe.Sizeof(records[0]), uintptr(unsafe.Pointer(&returned)))
	if status != 0 {
		return nil
	}
	length := int(returned) / int(unsafe.Sizeof(records[0]))
	if length <= 0 || length > len(records) {
		return nil
	}
	return records[:length]
}
func corePercentages(start, end []processorTime) []float64 {
	if len(start) == 0 || len(start) != len(end) {
		return nil
	}
	result := make([]float64, len(start))
	for index, first := range start {
		last := end[index]
		total := last.Kernel + last.User - first.Kernel - first.User
		idle := last.Idle - first.Idle
		if total > 0 && idle <= total {
			result[index] = 100 * float64(total-idle) / float64(total)
		}
	}
	return result
}

type performanceInfo struct {
	Size                                                                                uint32
	CommitTotal, CommitLimit, CommitPeak, PhysicalTotal, PhysicalAvailable, SystemCache uintptr
	KernelTotal, KernelPaged, KernelNonpaged, PageSize                                  uintptr
	Handles, Processes, Threads                                                         uint32
}
type processEntry struct {
	Size, Usage, PID        uint32
	Heap                    uintptr
	Module, Threads, Parent uint32
	Priority                int32
	Flags                   uint32
	Name                    [260]uint16
}
type memoryCounters struct {
	Size, Faults uint32
	Counters     [9]uintptr
}
type processDetails struct {
	PID          uint32   `json:"pid"`
	Name         string   `json:"name"`
	Threads      uint32   `json:"threads"`
	WorkingSet   uint64   `json:"working_set"`
	PrivateBytes uint64   `json:"private_bytes"`
	CPU          *float64 `json:"cpu,omitempty"`
}
type applicationDetails struct {
	Name         string   `json:"name"`
	Count        uint32   `json:"count"`
	WorkingSet   uint64   `json:"working_set"`
	PrivateBytes uint64   `json:"private_bytes"`
	CPU          *float64 `json:"cpu,omitempty"`
}

type processPrevious struct {
	created, ticks uint64
	at             time.Time
}
type networkRow struct {
	Luid                                                               uint64
	Index                                                              uint32
	GUID                                                               [16]byte
	Alias, Description                                                 [257]uint16
	PhysicalLength                                                     uint32
	Physical, Permanent                                                [32]byte
	MTU, Type, Tunnel, Media, PhysicalMedia, Access, Direction         uint32
	Flags                                                              uint8
	OperStatus, AdminStatus, MediaState                                uint32
	NetworkGUID                                                        [16]byte
	ConnectionType                                                     uint32
	TransmitSpeed, ReceiveSpeed                                        uint64
	InOctets, InUnicast, InNonUnicast, InDiscards, InErrors, InUnknown uint64
	InUnicastOctets, InMulticastOctets, InBroadcastOctets              uint64
	OutOctets, OutUnicast, OutNonUnicast, OutDiscards, OutErrors       uint64
	OutUnicastOctets, OutMulticastOctets, OutBroadcastOctets, OutQueue uint64
}
type networkPrevious struct {
	received, sent uint64
	at             time.Time
}
type runtimeSampler struct {
	diskQuery, diskRead, diskWrite, diskIdle uintptr
	processes                                map[uint32]processPrevious
	networks                                 map[string]networkPrevious
}

func newRuntimeSampler() *runtimeSampler {
	sampler := &runtimeSampler{processes: make(map[uint32]processPrevious), networks: make(map[string]networkPrevious)}
	sampler.startDiskCounters()
	return sampler
}
func (sampler *runtimeSampler) enrich(details *deviceDetails) {
	sampler.diskPerformance(details)
	info := performanceInfo{Size: uint32(unsafe.Sizeof(performanceInfo{}))}
	ok, _, _ := syscall.NewLazyDLL("psapi.dll").NewProc("GetPerformanceInfo").Call(uintptr(unsafe.Pointer(&info)), uintptr(info.Size))
	if ok != 0 {
		details.MemoryCached = uint64(info.SystemCache) * uint64(info.PageSize)
		details.ProcessCount, details.ThreadCount, details.HandleCount = info.Processes, info.Threads, info.Handles
	}
	type powerInfo struct{ Number, MaxMHz, CurrentMHz, LimitMHz, MaxIdle, CurrentIdle uint32 }
	count := runtime.NumCPU()
	power := make([]powerInfo, count)
	status, _, _ := syscall.NewLazyDLL("powrprof.dll").NewProc("CallNtPowerInformation").Call(
		11, 0, 0, uintptr(unsafe.Pointer(&power[0])), uintptr(len(power))*unsafe.Sizeof(power[0]))
	if status == 0 {
		var sum uint64
		for _, item := range power {
			sum += uint64(item.CurrentMHz)
		}
		details.CurrentMHz = uint32(sum / uint64(len(power)))
	}
	details.Processes, details.Applications = sampler.topProcesses()
	interfaces, _ := net.Interfaces()
	indexed := make(map[string]int)
	for _, nic := range interfaces {
		indexed[nic.Name] = nic.Index
	}
	nextNetworks := make(map[string]networkPrevious)
	for index := range details.Networks {
		nic := &details.Networks[index]
		interfaceIndex, exists := indexed[nic.Name]
		if !exists {
			continue
		}
		row := networkRow{Index: uint32(interfaceIndex)}
		result, _, _ := syscall.NewLazyDLL("iphlpapi.dll").NewProc("GetIfEntry2").Call(uintptr(unsafe.Pointer(&row)))
		if result != 0 {
			continue
		}
		nic.SpeedMbps = float64(max(row.TransmitSpeed, row.ReceiveSpeed)) / 1000000
		nic.Received, nic.Sent = row.InOctets, row.OutOctets
		nic.ReceiveErrors, nic.SendErrors = row.InErrors, row.OutErrors
		now := time.Now()
		if previous, ok := sampler.networks[nic.Name]; ok {
			elapsed := now.Sub(previous.at).Seconds()
			if elapsed > 0 && row.InOctets >= previous.received && row.OutOctets >= previous.sent {
				receive, send := float64(row.InOctets-previous.received)/elapsed, float64(row.OutOctets-previous.sent)/elapsed
				nic.ReceiveRate, nic.SendRate = &receive, &send
			}
		}
		nextNetworks[nic.Name] = networkPrevious{received: row.InOctets, sent: row.OutOctets, at: now}
	}
	sampler.networks = nextNetworks
}
func (sampler *runtimeSampler) topProcesses() ([]processDetails, []applicationDetails) {
	snapshot, _, _ := kernel.NewProc("CreateToolhelp32Snapshot").Call(2, 0)
	if snapshot == ^uintptr(0) {
		return nil, nil
	}
	defer syscall.CloseHandle(syscall.Handle(snapshot))
	entry := processEntry{Size: uint32(unsafe.Sizeof(processEntry{}))}
	ok, _, _ := kernel.NewProc("Process32FirstW").Call(snapshot, uintptr(unsafe.Pointer(&entry)))
	result := []processDetails{}
	next := make(map[uint32]processPrevious)
	for ok != 0 {
		handle, _, _ := kernel.NewProc("OpenProcess").Call(0x1000, 0, uintptr(entry.PID))
		if handle != 0 {
			counters := memoryCounters{Size: uint32(unsafe.Sizeof(memoryCounters{}))}
			read, _, _ := kernel.NewProc("K32GetProcessMemoryInfo").Call(handle, uintptr(unsafe.Pointer(&counters)), uintptr(counters.Size))
			if read != 0 {
				item := processDetails{PID: entry.PID, Name: syscall.UTF16ToString(entry.Name[:]), Threads: entry.Threads,
					WorkingSet: uint64(counters.Counters[1]), PrivateBytes: uint64(counters.Counters[8])}
				var created, exited, kernelTime, userTime uint64
				timed, _, _ := kernel.NewProc("GetProcessTimes").Call(handle, uintptr(unsafe.Pointer(&created)), uintptr(unsafe.Pointer(&exited)),
					uintptr(unsafe.Pointer(&kernelTime)), uintptr(unsafe.Pointer(&userTime)))
				if timed != 0 {
					now := time.Now()
					ticks := kernelTime + userTime
					if previous, exists := sampler.processes[entry.PID]; exists && created == previous.created && ticks >= previous.ticks {
						elapsed := now.Sub(previous.at).Seconds()
						if elapsed > 0 {
							cpu := min(100, 100*float64(ticks-previous.ticks)/10000000/elapsed/float64(runtime.NumCPU()))
							item.CPU = &cpu
						}
					}
					next[entry.PID] = processPrevious{created: created, ticks: ticks, at: now}
				}
				result = append(result, item)
			}
			syscall.CloseHandle(syscall.Handle(handle))
		}
		ok, _, _ = kernel.NewProc("Process32NextW").Call(snapshot, uintptr(unsafe.Pointer(&entry)))
	}
	grouped := make(map[string]*applicationDetails)
	for _, process := range result {
		group := grouped[process.Name]
		if group == nil {
			group = &applicationDetails{Name: process.Name}
			grouped[process.Name] = group
		}
		group.Count++
		group.WorkingSet += process.WorkingSet
		group.PrivateBytes += process.PrivateBytes
		if process.CPU != nil {
			if group.CPU == nil {
				value := 0.0
				group.CPU = &value
			}
			*group.CPU += *process.CPU
		}
	}
	applications := make([]applicationDetails, 0, len(grouped))
	for _, group := range grouped {
		if group.CPU != nil {
			*group.CPU = min(100, *group.CPU)
		}
		applications = append(applications, *group)
	}
	sort.Slice(applications, func(i, j int) bool { return applications[i].WorkingSet > applications[j].WorkingSet })
	if len(applications) > 256 {
		applications = applications[:256]
	}
	sampler.processes = next
	sort.Slice(result, func(i, j int) bool { return result[i].WorkingSet > result[j].WorkingSet })
	selected := make(map[uint32]bool)
	top := []processDetails{}
	for _, item := range result[:min(10, len(result))] {
		selected[item.PID] = true
		top = append(top, item)
	}
	sort.Slice(result, func(i, j int) bool {
		left, right := 0.0, 0.0
		if result[i].CPU != nil {
			left = *result[i].CPU
		}
		if result[j].CPU != nil {
			right = *result[j].CPU
		}
		return left > right
	})
	for _, item := range result[:min(10, len(result))] {
		if !selected[item.PID] {
			top = append(top, item)
			selected[item.PID] = true
		}
	}
	return top, applications
}
