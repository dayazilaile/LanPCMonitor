package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"net/http"
	"runtime"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"
)

type remoteInput struct {
	Kind   string  `json:"kind"`
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Action string  `json:"action"`
	Key    uint16  `json:"key"`
	Down   bool    `json:"down"`
	Text   string  `json:"text"`
}
type remotePoll struct {
	Session  string        `json:"session"`
	State    string        `json:"state"`
	Commands []remoteInput `json:"commands"`
}
type bitmapInfo struct {
	Size                   uint32
	Width, Height          int32
	Planes, Bits           uint16
	Compression, ImageSize uint32
	XPels, YPels           int32
	Used, Important        uint32
}

func assistRequest(ctx context.Context, client *http.Client, c config, endpoint string, payload any, result any) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.Server+"/api/assist/agent/"+endpoint, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("X-Device-Key", c.AssistKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("远程通道 HTTP %d", resp.StatusCode)
	}
	if result != nil {
		return json.NewDecoder(io.LimitReader(resp.Body, 131072)).Decode(result)
	}
	_, err = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return err
}
func captureDesktop() ([]byte, int, int, error) {
	gdi := syscall.NewLazyDLL("gdi32.dll")
	getMetric := func(index uintptr) int {
		value, _, _ := user32.NewProc("GetSystemMetrics").Call(index)
		return int(int32(value))
	}
	x, y, width, height := getMetric(76), getMetric(77), getMetric(78), getMetric(79)
	if width <= 0 || height <= 0 || width > 16384 || height > 16384 || width*height > 64000000 {
		return nil, 0, 0, errors.New("当前桌面尺寸无法采集")
	}
	dc, _, err := user32.NewProc("GetDC").Call(0)
	if dc == 0 {
		return nil, 0, 0, err
	}
	defer user32.NewProc("ReleaseDC").Call(0, dc)
	memoryDC, _, err := gdi.NewProc("CreateCompatibleDC").Call(dc)
	if memoryDC == 0 {
		return nil, 0, 0, err
	}
	defer gdi.NewProc("DeleteDC").Call(memoryDC)
	info := bitmapInfo{Size: 40, Width: int32(width), Height: -int32(height), Planes: 1, Bits: 32}
	var pixels unsafe.Pointer
	bitmap, _, err := gdi.NewProc("CreateDIBSection").Call(dc, uintptr(unsafe.Pointer(&info)), 0, uintptr(unsafe.Pointer(&pixels)), 0, 0)
	if bitmap == 0 || pixels == nil {
		return nil, 0, 0, err
	}
	defer gdi.NewProc("DeleteObject").Call(bitmap)
	previous, _, _ := gdi.NewProc("SelectObject").Call(memoryDC, bitmap)
	defer gdi.NewProc("SelectObject").Call(memoryDC, previous)
	ok, _, err := gdi.NewProc("BitBlt").Call(memoryDC, 0, 0, uintptr(width), uintptr(height), dc, uintptr(x), uintptr(y), 0x40cc0020)
	if ok == 0 {
		return nil, 0, 0, err
	}
	outputW, outputH := width, height
	if width > 1600 || height > 1600 {
		scale := float64(1600) / float64(max(width, height))
		outputW = max(1, int(float64(width)*scale))
		outputH = max(1, int(float64(height)*scale))
	}
	source := unsafe.Slice((*byte)(pixels), width*height*4)
	target := image.NewRGBA(image.Rect(0, 0, outputW, outputH))
	for row := 0; row < outputH; row++ {
		for column := 0; column < outputW; column++ {
			src := ((row*height/outputH)*width + column*width/outputW) * 4
			dst := row*target.Stride + column*4
			target.Pix[dst], target.Pix[dst+1], target.Pix[dst+2], target.Pix[dst+3] = source[src+2], source[src+1], source[src], 255
		}
	}
	var encoded bytes.Buffer
	if err := jpeg.Encode(&encoded, target, &jpeg.Options{Quality: 55}); err != nil {
		return nil, 0, 0, err
	}
	return encoded.Bytes(), outputW, outputH, nil
}
func sendInput(inputType uint32, data []byte) error {
	var input [40]byte
	binary.LittleEndian.PutUint32(input[:4], inputType)
	copy(input[8:], data)
	count, _, err := user32.NewProc("SendInput").Call(1, uintptr(unsafe.Pointer(&input[0])), 40)
	if count != 1 {
		return fmt.Errorf("Windows 拒绝桌面输入，高权限窗口或安全桌面可能受到限制：%v", err)
	}
	return nil
}
func keyInput(key uint16, down, unicode bool) error {
	var data [24]byte
	flags := uint32(0)
	if !down {
		flags |= 2
	}
	if unicode {
		flags |= 4
		binary.LittleEndian.PutUint16(data[2:4], key)
	} else {
		binary.LittleEndian.PutUint16(data[:2], key)
		switch key {
		case 33, 34, 35, 36, 37, 38, 39, 40, 45, 46, 91, 92, 93:
			flags |= 1
		}
	}
	binary.LittleEndian.PutUint32(data[4:8], flags)
	return sendInput(1, data[:])
}
func mouseInput(command remoteInput) error {
	if command.X < 0 || command.X > 1 || command.Y < 0 || command.Y > 1 {
		return errors.New("鼠标坐标无效")
	}
	flags := uint32(0x8000 | 0x4000 | 1)
	var wheel int32
	switch command.Action {
	case "move":
	case "left_down":
		flags |= 2
	case "left_up":
		flags |= 4
	case "right_down":
		flags |= 8
	case "right_up":
		flags |= 16
	case "wheel_up":
		flags |= 0x800
		wheel = 120
	case "wheel_down":
		flags |= 0x800
		wheel = -120
	default:
		return errors.New("鼠标动作无效")
	}
	var data [32]byte
	binary.LittleEndian.PutUint32(data[:4], uint32(command.X*65535))
	binary.LittleEndian.PutUint32(data[4:8], uint32(command.Y*65535))
	binary.LittleEndian.PutUint32(data[8:12], uint32(wheel))
	binary.LittleEndian.PutUint32(data[12:16], flags)
	return sendInput(0, data[:])
}

type inputState struct {
	keys        map[uint16]bool
	left, right bool
	x, y        float64
}

func (state *inputState) apply(command remoteInput) error {
	switch command.Kind {
	case "mouse":
		if err := mouseInput(command); err != nil {
			return err
		}
		state.x, state.y = command.X, command.Y
		switch command.Action {
		case "left_down":
			state.left = true
		case "left_up":
			state.left = false
		case "right_down":
			state.right = true
		case "right_up":
			state.right = false
		}
	case "key":
		if err := keyInput(command.Key, command.Down, false); err != nil {
			return err
		}
		state.keys[command.Key] = command.Down
	case "text":
		for _, character := range utf16.Encode([]rune(command.Text)) {
			if err := keyInput(character, true, true); err != nil {
				return err
			}
			if err := keyInput(character, false, true); err != nil {
				return err
			}
		}
	}
	return nil
}
func (state *inputState) release() {
	for key, down := range state.keys {
		if down {
			keyInput(key, false, false)
		}
	}
	if state.left {
		mouseInput(remoteInput{Action: "left_up", X: state.x, Y: state.y})
	}
	if state.right {
		mouseInput(remoteInput{Action: "right_up", X: state.x, Y: state.y})
	}
	state.keys = make(map[uint16]bool)
	state.left, state.right = false, false
}
func runAssistance(ctx context.Context, c config, status func(string), consent func(context.Context) bool, stop <-chan struct{}, active func(bool)) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	dpi := user32.NewProc("SetThreadDpiAwarenessContext")
	if dpi.Find() == nil {
		previous, _, _ := dpi.Call(^uintptr(3))
		if previous != 0 {
			defer dpi.Call(previous)
		}
	}
	client := &http.Client{Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	paired := false
	connected := false
	session := ""
	blockedSession := ""
	allowedSession := ""
	lastRequest := ""
	decision := false
	input := inputState{keys: make(map[uint16]bool)}
	defer input.release()
	defer active(false)
	for ctx.Err() == nil {
		if !paired {
			err := assistRequest(ctx, client, c, "register", map[string]any{"id": c.ID}, nil)
			if err != nil {
				status("网页远程协助配对暂不可用：" + err.Error())
				select {
				case <-ctx.Done():
					return
				case <-time.After(5 * time.Second):
				}
				continue
			}
			paired = true
		}
		var poll remotePoll
		err := assistRequest(ctx, client, c, "poll", map[string]any{"id": c.ID}, &poll)
		if err != nil {
			if connected {
				status("网页协助通道断开：" + err.Error())
				connected = false
			}
			// Re-register after outages, including a rebuilt collector database.
			paired = false
			if session != "" {
				input.release()
				session = ""
				active(false)
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(2 * time.Second):
			}
			continue
		}
		if !connected {
			status("网页协助通道已连接，等待主控请求。")
			connected = true
		}
		if poll.State == "pending" {
			select {
			case <-stop:
			default:
			}
			if poll.Session != lastRequest {
				decision = consent(ctx)
				lastRequest = poll.Session
			}
			accepted := decision
			if accepted {
				allowedSession = poll.Session
			}
			if ctx.Err() != nil {
				return
			}
			answerErr := assistRequest(ctx, client, c, "answer", map[string]any{"id": c.ID, "session": poll.Session, "accepted": accepted}, nil)
			if accepted && answerErr == nil {
				session = poll.Session
				active(true)
				status("网页远程协助已获本机允许，右键托盘可结束。")
			}
		} else if poll.State == "active" {
			if poll.Session == blockedSession || poll.Session != allowedSession {
				assistRequest(ctx, client, c, "end", map[string]any{"id": c.ID, "session": poll.Session}, nil)
				select {
				case <-ctx.Done():
					return
				case <-time.After(time.Second):
				}
				continue
			}
			if session != poll.Session {
				active(true)
			}
			session = poll.Session
			select {
			case <-stop:
				blockedSession = session
				input.release()
				active(false)
				assistRequest(ctx, client, c, "end", map[string]any{"id": c.ID, "session": session}, nil)
				input.release()
				session = ""
				active(false)
				status("本机已结束远程协助。")
				continue
			default:
			}
			for _, command := range poll.Commands {
				if err := input.apply(command); err != nil {
					status(err.Error())
					break
				}
			}
			frame, width, height, captureErr := captureDesktop()
			if captureErr == nil {
				assistRequest(ctx, client, c, "frame", map[string]any{"id": c.ID, "session": session,
					"width": width, "height": height, "frame": base64.StdEncoding.EncodeToString(frame)}, nil)
			} else {
				status("桌面暂不可用：" + captureErr.Error())
			}
		} else if session != "" {
			input.release()
			session = ""
			active(false)
			status("远程协助已结束。")
		}
		delay := time.Second
		if poll.State == "idle" {
			delay = 2 * time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
	}
}
