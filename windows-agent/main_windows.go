package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"
	"unsafe"
)

type config struct {
	AllowAssist bool
	AllowWake   bool
	AssistKey   string
	Server      string
	Token       string
	ID          string
	Name        string
}

type sample struct {
	CoreUsage []float64      `json:"-"`
	ID        string         `json:"id"`
	Name      string         `json:"name"`
	OS        string         `json:"os"`
	CPU       float64        `json:"cpu"`
	Memory    float64        `json:"memory"`
	Disk      float64        `json:"disk"`
	SampleID  string         `json:"sample_id"`
	SampledAt float64        `json:"sampled_at"`
	Details   *deviceDetails `json:"details,omitempty"`
}

type memoryStatus struct {
	Length, Load                                                       uint32
	TotalPhysical, AvailablePhysical, TotalPageFile, AvailablePageFile uint64
	TotalVirtual, AvailableVirtual, AvailableExtendedVirtual           uint64
}

var (
	kernel         = syscall.NewLazyDLL("kernel32.dll")
	getSystemTimes = kernel.NewProc("GetSystemTimes")
	getMemory      = kernel.NewProc("GlobalMemoryStatusEx")
	getDisk        = kernel.NewProc("GetDiskFreeSpaceExW")
)

func ticks() (idle, total uint64, err error) {
	var i, k, u uint64
	ok, _, callErr := getSystemTimes.Call(uintptr(unsafe.Pointer(&i)), uintptr(unsafe.Pointer(&k)), uintptr(unsafe.Pointer(&u)))
	if ok == 0 {
		return 0, 0, callErr
	}
	return i, k + u, nil
}

func collect(c config) (sample, error) {
	idle, total, err := ticks()
	if err != nil {
		return sample{}, err
	}
	cores := processorTimes()
	time.Sleep(time.Second)
	endIdle, endTotal, err := ticks()
	if err != nil {
		return sample{}, err
	}
	var cpu float64
	if endTotal > total && endIdle >= idle && endIdle-idle <= endTotal-total {
		cpu = 100 * float64((endTotal-total)-(endIdle-idle)) / float64(endTotal-total)
	}
	memory := memoryStatus{Length: uint32(unsafe.Sizeof(memoryStatus{}))}
	if ok, _, err := getMemory.Call(uintptr(unsafe.Pointer(&memory))); ok == 0 {
		return sample{}, err
	}
	drive := os.Getenv("SystemDrive")
	if drive == "" {
		drive = "C:"
	}
	root, err := syscall.UTF16PtrFromString(drive + "\\")
	if err != nil {
		return sample{}, err
	}
	var capacity, free uint64
	if ok, _, err := getDisk.Call(uintptr(unsafe.Pointer(root)), 0, uintptr(unsafe.Pointer(&capacity)), uintptr(unsafe.Pointer(&free))); ok == 0 {
		return sample{}, err
	}
	if capacity == 0 || free > capacity {
		return sample{}, errors.New("disk capacity unavailable")
	}
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return sample{}, err
	}
	return sample{CoreUsage: corePercentages(cores, processorTimes()), ID: c.ID, Name: c.Name, OS: "Windows", CPU: cpu, Memory: float64(memory.Load),
		Disk: 100 * float64(capacity-free) / float64(capacity), SampleID: hex.EncodeToString(random[:]),
		SampledAt: float64(time.Now().UnixMilli()) / 1000}, nil
}

func store(queue string, record sample) error {
	data, err := json.Marshal(record)
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(queue, ".pending-*")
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
	name := fmt.Sprintf("%019d-%s.json", int64(record.SampledAt*1000), record.SampleID)
	return os.Rename(file.Name(), filepath.Join(queue, name))
}

func upload(ctx context.Context, client *http.Client, c config, queue string) (int, error) {
	files, err := os.ReadDir(queue)
	if err != nil {
		return 0, err
	}
	var paths []string
	var records []json.RawMessage
	batchBytes := 2
	for _, file := range files {
		if file.IsDir() || !strings.HasSuffix(file.Name(), ".json") {
			continue
		}
		path := filepath.Join(queue, file.Name())
		data, err := os.ReadFile(path)
		if err != nil {
			return 0, err
		}
		if len(records) != 0 && batchBytes+len(data)+1 > 1500000 {
			break
		}
		batchBytes += len(data) + 1
		paths = append(paths, path)
		records = append(records, data)
		if len(records) == 100 {
			break
		}
	}
	if len(records) == 0 {
		return 0, nil
	}
	body, err := json.Marshal(records)
	if err != nil {
		return 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.Server+"/api/reports", bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	var result struct{ OK bool }
	if resp.StatusCode != 200 {
		return 0, fmt.Errorf("server returned HTTP %d", resp.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&result); err != nil || !result.OK {
		return 0, errors.New("server did not acknowledge the batch")
	}
	for _, path := range paths {
		if err := os.Remove(path); err != nil {
			return 0, err
		}
	}
	return len(paths), nil
}

func validate(c *config) error {
	c.Server = strings.TrimRight(strings.TrimSpace(c.Server), "/")
	if !strings.Contains(c.Server, "://") {
		c.Server = "http://" + c.Server
	}
	address, err := url.Parse(c.Server)
	if err != nil || address.Hostname() == "" || (address.Scheme != "http" && address.Scheme != "https") ||
		address.User != nil || address.Path != "" || address.RawQuery != "" || address.Fragment != "" {
		return errors.New("主控地址无效，请填写 IP:端口，或 http(s)://地址:端口")
	}
	if address.Port() == "" && address.Scheme == "http" {
		c.Server += ":3000"
	}
	for _, field := range []string{c.ID, c.Name} {
		if strings.TrimSpace(field) != field || field == "" || utf8.RuneCountInString(field) > 128 {
			return errors.New("设备 ID 和名称须为 1 到 128 个字符，首尾不能有空格")
		}
	}
	if c.Token == "" || strings.IndexFunc(c.Token, func(r rune) bool { return r <= ' ' || r >= 127 }) >= 0 {
		return errors.New("请输入控制端设置的上报令牌（英文、数字或符号，无空格）")
	}
	return nil
}

func collectAndUpload(ctx context.Context, c config, dataDir string, status func(string)) {
	queue := filepath.Join(dataDir, "queue")
	if err := os.MkdirAll(queue, 0700); err != nil {
		status("本机队列创建失败：" + err.Error())
		return
	}
	client := &http.Client{Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	var uploadWorker sync.WaitGroup
	uploadWorker.Add(1)
	go func() {
		defer uploadWorker.Done()
		for ctx.Err() == nil {
			count, err := upload(ctx, client, c, queue)
			if err != nil && ctx.Err() == nil {
				status("连接暂不可用，记录保存在本机。 " + err.Error())
			} else if count != 0 {
				status(fmt.Sprintf("已上传 %d 条记录 · %s", count, time.Now().Format("15:04:05")))
				continue
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(5 * time.Second):
			}
		}
	}()
	defer uploadWorker.Wait()
	hardware := readInventory(ctx)
	sampler := newRuntimeSampler()
	defer sampler.close()
	for ctx.Err() == nil {
		start := time.Now()
		record, err := collect(c)
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			enrich(&record, hardware)
			record.Details.AssistEnabled = c.AllowAssist
			record.Details.WakeEnabled = c.AllowWake
			record.Details.RDP = localRDP()
			sampler.enrich(record.Details)
			err = store(queue, record)
		}
		if err != nil {
			status("采样保存失败：" + err.Error())
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Until(start.Add(15 * time.Second))):
		}
	}
}

var agentLogger *log.Logger

func main() {
	executable, err := os.Executable()
	if err != nil {
		showError(err.Error())
		os.Exit(1)
	}
	path := filepath.Join(filepath.Dir(executable), "agent.log")
	output, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		showError("无法在软件根目录写入日志，请检查目录权限。\n" + path + "\n" + err.Error())
		os.Exit(1)
	}
	defer output.Close()
	agentLogger = log.New(output, "", log.LstdFlags)
	agentLogger.Print("LanPCMonitor agent started")
	if err := runApplication(); err != nil {
		agentLogger.Print(err)
		showError(err.Error())
		os.Exit(1)
	}
}
