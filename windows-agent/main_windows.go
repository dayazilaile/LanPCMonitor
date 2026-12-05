package main

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
	"unsafe"
)

type config struct {
	Server string
	Token  string
	ID     string
	Name   string
}

type sample struct {
	ID        string  `json:"id"`
	Name      string  `json:"name"`
	OS        string  `json:"os"`
	CPU       float64 `json:"cpu"`
	Memory    float64 `json:"memory"`
	Disk      float64 `json:"disk"`
	SampleID  string  `json:"sample_id"`
	SampledAt float64 `json:"sampled_at"`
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
	return sample{ID: c.ID, Name: c.Name, OS: "Windows", CPU: cpu, Memory: float64(memory.Load),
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

func upload(client *http.Client, c config, queue string) (int, error) {
	files, err := os.ReadDir(queue)
	if err != nil {
		return 0, err
	}
	var paths []string
	var records []json.RawMessage
	for _, file := range files {
		if file.IsDir() || !strings.HasSuffix(file.Name(), ".json") {
			continue
		}
		path := filepath.Join(queue, file.Name())
		data, err := os.ReadFile(path)
		if err != nil {
			return 0, err
		}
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
	req, err := http.NewRequest(http.MethodPost, c.Server+"/api/reports", bytes.NewReader(body))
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
		return errors.New("invalid server address; enter an IP:port or http(s)://host:port")
	}
	if address.Port() == "" && address.Scheme == "http" {
		c.Server += ":3000"
	}
	for _, field := range []string{c.ID, c.Name} {
		if strings.TrimSpace(field) != field || field == "" || utf8.RuneCountInString(field) > 128 {
			return errors.New("device ID and name must contain 1–128 characters with no surrounding spaces")
		}
	}
	if c.Token == "" || strings.IndexFunc(c.Token, func(r rune) bool { return r <= ' ' || r >= 127 }) >= 0 {
		return errors.New("enter the reporting token from the dashboard server")
	}
	return nil
}

func loadConfig(path string, configure, background bool) (config, error) {
	var c config
	data, err := os.ReadFile(path)
	if err == nil {
		if err := json.Unmarshal(data, &c); err != nil {
			return c, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return c, err
	}
	if !configure && (err == nil || background) {
		return c, validate(&c)
	}
	if c.ID == "" {
		c.ID, err = os.Hostname()
		if err != nil {
			return c, err
		}
		c.Name = c.ID
	}
	reader := bufio.NewReader(os.Stdin)
	fmt.Print("Dashboard IP or URL (example: 192.168.1.20:3000): ")
	address, err := reader.ReadString('\n')
	if err != nil {
		return c, err
	}
	fmt.Print("Reporting token: ")
	token, err := reader.ReadString('\n')
	if err != nil {
		return c, err
	}
	c.Server, c.Token = strings.TrimSpace(address), strings.TrimSpace(token)
	if err := validate(&c); err != nil {
		return c, err
	}
	data, err = json.MarshalIndent(c, "", "  ")
	if err != nil {
		return c, err
	}
	return c, os.WriteFile(path, data, 0600)
}

func run() error {
	dataDir := flag.String("data", filepath.Join(os.Getenv("LOCALAPPDATA"), "DeviceMonitor"), "configuration and queue directory")
	configure := flag.Bool("configure", false, "edit the dashboard address and token")
	background := flag.Bool("background", false, "start using saved configuration without prompting")
	flag.Parse()
	if err := os.MkdirAll(*dataDir, 0700); err != nil {
		return err
	}
	c, err := loadConfig(filepath.Join(*dataDir, "config.json"), *configure, *background)
	if err != nil {
		return err
	}
	if *configure {
		fmt.Println("Configuration saved.")
		return nil
	}
	queue := filepath.Join(*dataDir, "queue")
	if err := os.MkdirAll(queue, 0700); err != nil {
		return err
	}
	client := &http.Client{Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	go func() {
		for {
			count, err := upload(client, c, queue)
			if err != nil {
				fmt.Fprintln(os.Stderr, "Upload deferred; queued samples will be retried:", err)
			} else if count != 0 {
				fmt.Println("Uploaded " + strconv.Itoa(count) + " sample(s).")
				continue
			}
			time.Sleep(5 * time.Second)
		}
	}()
	fmt.Println("LanPCMonitor - Collecting status every 15 seconds. Queue:", queue)
	for {
		start := time.Now()
		record, err := collect(c)
		if err == nil {
			err = store(queue, record)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, "Could not save sample:", err)
		}
		time.Sleep(time.Until(start.Add(15 * time.Second)))
	}
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
