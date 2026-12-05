package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
	"unsafe"
)

func TestNativeStructureLayouts(t *testing.T) {
	if unsafe.Sizeof(uintptr(0)) != 8 {
		t.Skip("Windows x64 layout test")
	}
	for name, value := range map[string]struct{ actual, expected uintptr }{
		"windowClass":      {unsafe.Sizeof(windowClass{}), 80},
		"message":          {unsafe.Sizeof(message{}), 48},
		"notificationIcon": {unsafe.Sizeof(notifyIcon{}), 976},
		"memoryStatus":     {unsafe.Sizeof(memoryStatus{}), 64},
	} {
		if value.actual != value.expected {
			t.Errorf("%s size = %d, expected %d", name, value.actual, value.expected)
		}
	}
}
func TestRealWindowsSample(t *testing.T) {
	record, err := collect(config{ID: "test", Name: "Test"})
	if err != nil {
		t.Fatal(err)
	}
	enrich(&record, inventory{OS: "Windows"})
	if record.CPU < 0 || record.CPU > 100 || record.Memory < 0 || record.Memory > 100 {
		t.Fatal("invalid usage")
	}
	if record.Details.MemoryTotal == 0 || len(record.Details.Disks) == 0 || record.Details.Uptime <= 0 {
		t.Fatal("missing native memory, disk or uptime details")
	}
}
func TestDurableQueueRetries(t *testing.T) {
	queue := t.TempDir()
	record := sample{ID: "test", Name: "Test", OS: "Windows", SampleID: "sample", SampledAt: float64(time.Now().Unix())}
	if err := store(queue, record); err != nil {
		t.Fatal(err)
	}
	accept := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-token" {
			t.Error("missing auth")
		}
		var reports []sample
		if err := json.NewDecoder(r.Body).Decode(&reports); err != nil {
			t.Error(err)
		}
		if len(reports) != 1 || reports[0].SampleID != "sample" {
			t.Error("invalid batch")
		}
		if !accept {
			w.WriteHeader(503)
			return
		}
		w.Write([]byte(`{"ok":true}`))
	}))
	defer server.Close()
	c := config{Server: server.URL, Token: "test-token"}
	if _, err := upload(context.Background(), server.Client(), c, queue); err == nil {
		t.Fatal("expected failure")
	}
	files, _ := filepath.Glob(filepath.Join(queue, "*.json"))
	if len(files) != 1 {
		t.Fatal("failed upload removed pending report")
	}
	if _, err := os.ReadFile(files[0]); err != nil {
		t.Fatal(err)
	}
	accept = true
	count, err := upload(context.Background(), server.Client(), c, queue)
	if err != nil || count != 1 {
		t.Fatalf("upload: %d %v", count, err)
	}
	files, _ = filepath.Glob(filepath.Join(queue, "*.json"))
	if len(files) != 0 {
		t.Fatal("acknowledged report was not removed")
	}
}
