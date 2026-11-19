package platform

// Minimal RFC 6455 text-frame WebSocket for log subscriptions. The browser
// dashboard uses SSE; WebSocket is retained for API compatibility and tools.

import (
	"bufio"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

func (a *App) websocketLogs(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Upgrade") != "websocket" || !strings.Contains(strings.ToLower(r.Header.Get("Connection")), "upgrade") || r.Header.Get("Sec-WebSocket-Version") != "13" {
		fail(w, 400, "WebSocket upgrade required")
		return
	}
	if origin := r.Header.Get("Origin"); origin != "" && !sameOrigin(origin, r) {
		fail(w, 403, "WebSocket origin denied")
		return
	}
	key := r.Header.Get("Sec-WebSocket-Key")
	kb, err := base64.StdEncoding.DecodeString(key)
	if err != nil || len(kb) != 16 {
		fail(w, 400, "invalid websocket key")
		return
	}
	hij, ok := w.(http.Hijacker)
	if !ok {
		fail(w, 500, "websocket not supported")
		return
	}
	conn, buf, err := hij.Hijack()
	if err != nil {
		return
	}
	defer conn.Close()
	h := sha1.Sum([]byte(key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	_, _ = fmt.Fprintf(buf, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: %s\r\n\r\n", base64.StdEncoding.EncodeToString(h[:]))
	_ = buf.Flush()
	var writeMu sync.Mutex
	write := func(op byte, data []byte) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		if len(data) > 65535 {
			return fmt.Errorf("frame too large")
		}
		frame := []byte{0x80 | op}
		if len(data) < 126 {
			frame = append(frame, byte(len(data)))
		} else {
			frame = append(frame, 126, byte(len(data)>>8), byte(len(data)))
		}
		if _, err := buf.Write(frame); err != nil {
			return err
		}
		if _, err := buf.Write(data); err != nil {
			return err
		}
		return buf.Flush()
	}
	_ = write(1, []byte(`{"type":"connected","message":"日志订阅已建立"}`))
	done := make(chan struct{})
	sub := a.events.Subscribe()
	defer a.events.Unsubscribe(sub)
	var subsMu sync.RWMutex
	var subscribed int64
	go func() {
		defer close(done)
		for {
			op, data, err := readWSFrame(buf.Reader)
			if err != nil {
				return
			}
			switch op {
			case 8:
				return
			case 9:
				if write(10, data) != nil {
					return
				}
			case 1:
				var v struct {
					Type        string `json:"type"`
					TaskID      any    `json:"taskId"`
					ExecutionID any    `json:"executionId"`
				}
				if json.Unmarshal(data, &v) == nil {
					if v.Type == "subscribe" {
						value := v.ExecutionID
						if value == nil {
							value = v.TaskID
						}
						id := parseAnyID(value)
						subsMu.Lock()
						subscribed = id
						subsMu.Unlock()
						_ = write(1, []byte(`{"type":"subscribed"}`))
					} else if v.Type == "unsubscribe" {
						subsMu.Lock()
						subscribed = 0
						subsMu.Unlock()
					}
				}
			}
		}
	}()
	for {
		select {
		case <-done:
			return
		case l := <-sub:
			subsMu.RLock()
			id := subscribed
			subsMu.RUnlock()
			if id == 0 || l.ExecutionID == id {
				b, _ := json.Marshal(l)
				if write(1, b) != nil {
					return
				}
			}
		}
	}
}
func parseAnyID(v any) int64 {
	switch x := v.(type) {
	case float64:
		return int64(x)
	case string:
		n, _ := strconv.ParseInt(x, 10, 64)
		return n
	}
	return 0
}
func readWSFrame(r *bufio.Reader) (byte, []byte, error) {
	h := make([]byte, 2)
	if _, err := io.ReadFull(r, h); err != nil {
		return 0, nil, err
	}
	if h[0]&0x70 != 0 || h[0]&0x80 == 0 {
		return 0, nil, fmt.Errorf("unsupported fragmented frame")
	}
	if h[1]&0x80 == 0 {
		return 0, nil, fmt.Errorf("client frames must be masked")
	}
	length := uint64(h[1] & 0x7f)
	if length == 126 {
		var b [2]byte
		if _, err := io.ReadFull(r, b[:]); err != nil {
			return 0, nil, err
		}
		length = uint64(binary.BigEndian.Uint16(b[:]))
	} else if length == 127 {
		var b [8]byte
		if _, err := io.ReadFull(r, b[:]); err != nil {
			return 0, nil, err
		}
		length = binary.BigEndian.Uint64(b[:])
	}
	if length > 65536 {
		return 0, nil, fmt.Errorf("frame too large")
	}
	mask := make([]byte, 4)
	if _, err := io.ReadFull(r, mask); err != nil {
		return 0, nil, err
	}
	data := make([]byte, length)
	if _, err := io.ReadFull(r, data); err != nil {
		return 0, nil, err
	}
	for i := range data {
		data[i] ^= mask[i%4]
	}
	return h[0] & 0xf, data, nil
}
