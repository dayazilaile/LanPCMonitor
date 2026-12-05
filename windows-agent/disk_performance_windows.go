package main

import (
	"math"
	"syscall"
	"unsafe"
)

var pdh = syscall.NewLazyDLL("pdh.dll")

func (sampler *runtimeSampler) startDiskCounters() {
	var query uintptr
	status, _, _ := pdh.NewProc("PdhOpenQueryW").Call(0, 0, uintptr(unsafe.Pointer(&query)))
	if status != 0 {
		return
	}
	sampler.diskQuery = query
	counters := []struct {
		path        string
		destination *uintptr
	}{
		{`\PhysicalDisk(_Total)\Disk Read Bytes/sec`, &sampler.diskRead},
		{`\PhysicalDisk(_Total)\Disk Write Bytes/sec`, &sampler.diskWrite},
		{`\PhysicalDisk(_Total)\% Idle Time`, &sampler.diskIdle},
	}
	for _, counter := range counters {
		status, _, _ = pdh.NewProc("PdhAddEnglishCounterW").Call(query, uintptr(unsafe.Pointer(wide(counter.path))), 0,
			uintptr(unsafe.Pointer(counter.destination)))
		if status != 0 {
			sampler.close()
			return
		}
	}
	pdh.NewProc("PdhCollectQueryData").Call(query)
}
func (sampler *runtimeSampler) close() {
	if sampler.diskQuery != 0 {
		pdh.NewProc("PdhCloseQuery").Call(sampler.diskQuery)
		sampler.diskQuery = 0
	}
}
func diskCounter(counter uintptr) *float64 {
	var value struct {
		Status uint32
		Number float64
	}
	status, _, _ := pdh.NewProc("PdhGetFormattedCounterValue").Call(counter, 0x200, 0, uintptr(unsafe.Pointer(&value)))
	if status != 0 || value.Status > 1 || math.IsNaN(value.Number) || math.IsInf(value.Number, 0) {
		return nil
	}
	result := max(0, value.Number)
	return &result
}
func (sampler *runtimeSampler) diskPerformance(details *deviceDetails) {
	if sampler.diskQuery == 0 {
		return
	}
	status, _, _ := pdh.NewProc("PdhCollectQueryData").Call(sampler.diskQuery)
	if status != 0 {
		return
	}
	details.DiskReadRate = diskCounter(sampler.diskRead)
	details.DiskWriteRate = diskCounter(sampler.diskWrite)
	if idle := diskCounter(sampler.diskIdle); idle != nil {
		active := max(0, min(100, 100-*idle))
		details.DiskActive = &active
	}
}
