package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"runtime"
	"sync"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

func TestExtendedWindowsLayouts(t *testing.T) {
	if unsafe.Sizeof(uintptr(0)) != 8 {
		t.Skip("x64 layouts")
	}
	for name, pair := range map[string][2]uintptr{
		"networkRow":             {unsafe.Sizeof(networkRow{}), 1352},
		"network receive offset": {unsafe.Offsetof(networkRow{}.InOctets), 1208},
		"performanceInfo":        {unsafe.Sizeof(performanceInfo{}), 104},
		"processEntry":           {unsafe.Sizeof(processEntry{}), 568},
		"memoryCounters":         {unsafe.Sizeof(memoryCounters{}), 80},
		"processorTime":          {unsafe.Sizeof(processorTime{}), 48},
		"bitmapInfo":             {unsafe.Sizeof(bitmapInfo{}), 40},
	} {
		if pair[0] != pair[1] {
			t.Errorf("%s = %d, expected %d", name, pair[0], pair[1])
		}
	}
}
func TestDetailedWindowsMetrics(t *testing.T) {
	hardware := readInventory(context.Background())
	if hardware.CPUModel == "" || len(hardware.Processors) == 0 {
		t.Fatal("CIM processor inventory missing")
	}
	record, err := collect(config{ID: "test", Name: "Test"})
	if err != nil {
		t.Fatal(err)
	}
	enrich(&record, hardware)
	sampler := newRuntimeSampler()
	defer sampler.close()
	sampler.enrich(record.Details)
	if len(record.CoreUsage) == 0 {
		t.Fatal("logical processor metrics missing")
	}
	if len(record.Details.Processes) == 0 || len(record.Details.Applications) == 0 {
		t.Fatal("process metrics missing")
	}
	if record.Details.ProcessCount == 0 {
		t.Fatal("system process count missing")
	}
	if _, err := json.Marshal(record); err != nil {
		t.Fatal(err)
	}
}
func TestAssistanceRequiresLocalConsent(t *testing.T) {
	for _, scenario := range []struct {
		name    string
		allow   bool
		initial string
	}{
		{"accepted", true, "pending"}, {"declined", false, "pending"}, {"unapproved active", false, "active"},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			state := scenario.initial
			var mutex sync.Mutex
			frameReceived := false
			asked := false
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "Bearer test-token" || r.Header.Get("X-Device-Key") != "test-key" {
					t.Error("agent credentials missing")
				}
				mutex.Lock()
				defer mutex.Unlock()
				switch r.URL.Path {
				case "/api/assist/agent/register":
					w.Write([]byte(`{"ok":true}`))
				case "/api/assist/agent/poll":
					json.NewEncoder(w).Encode(remotePoll{Session: "session", State: state})
				case "/api/assist/agent/answer":
					var body struct{ Accepted bool }
					json.NewDecoder(r.Body).Decode(&body)
					if body.Accepted {
						state = "active"
					} else {
						state = "idle"
						cancel()
					}
					w.Write([]byte(`{"ok":true}`))
				case "/api/assist/agent/end":
					state = "idle"
					cancel()
					w.Write([]byte(`{"ok":true}`))
				case "/api/assist/agent/frame":
					if !scenario.allow {
						t.Error("desktop shared without local approval")
					}
					var body struct {
						Frame         string
						Width, Height int
					}
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
						t.Error(err)
					}
					data, err := base64.StdEncoding.DecodeString(body.Frame)
					if err != nil {
						t.Error(err)
					}
					configuration, err := jpeg.DecodeConfig(bytes.NewReader(data))
					if err != nil {
						t.Error(err)
					}
					if configuration.Width != body.Width || configuration.Height != body.Height {
						t.Error("frame dimensions mismatch")
					}
					frameReceived = true
					w.Write([]byte(`{"ok":true}`))
					cancel()
				default:
					t.Errorf("unexpected path %s", r.URL.Path)
				}
			}))
			defer server.Close()
			runAssistance(ctx, config{ID: "test", Token: "test-token", Server: server.URL, AssistKey: "test-key"}, func(string) {},
				func(context.Context) bool { asked = true; return scenario.allow }, make(chan struct{}), func(bool) {})
			mutex.Lock()
			defer mutex.Unlock()
			if scenario.allow && !frameReceived {
				t.Fatal("approved remote session produced no frame")
			}
			if !scenario.allow && frameReceived {
				t.Fatal("unapproved frame")
			}
			if scenario.initial == "active" && asked {
				t.Fatal("stale active session should be rejected")
			}
			if scenario.initial == "pending" && !asked {
				t.Fatal("local consent callback was skipped")
			}
		})
	}
}

// Input is sent only while this test's own window owns the foreground and focus.
func TestRemoteInputOnOwnedWindow(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	instance, _, _ := kernel.NewProc("GetModuleHandleW").Call(0)
	procedure := syscall.NewCallback(func(window uintptr, event uint32, wparam, lparam uintptr) uintptr {
		value, _, _ := user32.NewProc("DefWindowProcW").Call(window, uintptr(event), wparam, lparam)
		return value
	})
	name := wide(fmt.Sprintf("LanPCMonitorInputTest%d", time.Now().UnixNano()))
	class := windowClass{Procedure: procedure, Instance: instance, Name: name, Background: 6}
	class.Size = uint32(unsafe.Sizeof(class))
	if registered, _, err := user32.NewProc("RegisterClassExW").Call(uintptr(unsafe.Pointer(&class))); registered == 0 {
		t.Fatal(err)
	}
	defer user32.NewProc("UnregisterClassW").Call(uintptr(unsafe.Pointer(name)), instance)
	window, _, err := user32.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(name)),
		uintptr(unsafe.Pointer(wide("LanPCMonitor input verification"))), 0x10cf0000, 100, 100, 460, 220, 0, 0, instance, 0)
	if window == 0 {
		t.Fatal(err)
	}
	defer user32.NewProc("DestroyWindow").Call(window)
	edit, _, err := user32.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(wide("EDIT"))), 0,
		0x50800080, 20, 20, 380, 40, window, 0, instance, 0)
	if edit == 0 {
		t.Fatal(err)
	}
	user32.NewProc("ShowWindow").Call(window, 5)
	user32.NewProc("SetForegroundWindow").Call(window)
	user32.NewProc("SetFocus").Call(edit)
	foreground, _, _ := user32.NewProc("GetForegroundWindow").Call()
	focus, _, _ := user32.NewProc("GetFocus").Call()
	if foreground != window || focus != edit {
		t.Skip("test desktop does not permit foreground input")
	}
	var rect struct{ Left, Top, Right, Bottom int32 }
	user32.NewProc("GetWindowRect").Call(edit, uintptr(unsafe.Pointer(&rect)))
	getMetric := func(index uintptr) int32 {
		value, _, _ := user32.NewProc("GetSystemMetrics").Call(index)
		return int32(value)
	}
	x := (float64(rect.Left+rect.Right)/2 - float64(getMetric(76))) / float64(getMetric(78))
	y := (float64(rect.Top+rect.Bottom)/2 - float64(getMetric(77))) / float64(getMetric(79))
	state := inputState{keys: make(map[uint16]bool)}
	defer state.release()
	for _, command := range []remoteInput{
		{Kind: "mouse", X: x, Y: y, Action: "left_down"}, {Kind: "mouse", X: x, Y: y, Action: "left_up"},
		{Kind: "text", Text: "first"}, {Kind: "key", Key: 16, Down: true}, {Kind: "key", Key: 36, Down: true},
		{Kind: "key", Key: 36, Down: false}, {Kind: "key", Key: 16, Down: false}, {Kind: "text", Text: "远程测试"},
	} {
		if err := state.apply(command); err != nil {
			t.Fatal(err)
		}
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		var msg message
		for {
			available, _, _ := user32.NewProc("PeekMessageW").Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0, 1)
			if available == 0 {
				break
			}
			user32.NewProc("TranslateMessage").Call(uintptr(unsafe.Pointer(&msg)))
			user32.NewProc("DispatchMessageW").Call(uintptr(unsafe.Pointer(&msg)))
		}
		if windowText(edit) == "远程测试" {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("native keyboard/text input result = %q", windowText(edit))
}
