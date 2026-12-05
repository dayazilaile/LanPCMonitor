package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"sync"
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
