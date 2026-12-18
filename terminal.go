package main

import (
	_ "embed"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// A v1 Ghostty snapshot of an empty 80×24 terminal. PTY bytes follow it.
//
//go:embed blank.snp
var blankSnapshot []byte

type terminalSize struct {
	Rows, Columns, Width, Height uint16
}

type terminalEndpoint interface {
	io.ReadWriteCloser
	resize(terminalSize) error
	wait()
	kill()
}

type terminal struct {
	mu        sync.Mutex
	master    terminalEndpoint
	history   []byte
	offset    uint64
	changed   chan struct{}
	done      chan struct{}
	input     chan string
	size      terminalSize
	exited    bool
	captures  []captureBlob
	captureID uint64
}

func newTerminal(options launchOptions) (*terminal, error) {
	master, err := launchTerminal(options)
	if err != nil {
		return nil, err
	}
	t := &terminal{master: master,
		changed: make(chan struct{}), done: make(chan struct{}), input: make(chan string, 64),
		size: terminalSize{Rows: 24, Columns: 80, Width: 640, Height: 384}}
	go t.readPTY()
	go t.writePTY()
	return t, nil
}

func (t *terminal) notify() {
	close(t.changed)
	t.changed = make(chan struct{})
}

func (t *terminal) close() {
	t.master.kill()
	_ = t.master.Close()
}

func (t *terminal) readPTY() {
	defer t.master.Close()
	buf := make([]byte, terminalReadSize)
	for {
		n, err := t.master.Read(buf)
		if n > 0 {
			t.mu.Lock()
			if excess := len(t.history) + n - historyLimit; excess > 0 {
				t.offset += uint64(excess)
				t.history = t.history[excess:]
			}
			t.history = append(t.history, buf[:n]...)
			t.notify()
			t.mu.Unlock()
		}
		if err != nil {
			break
		}
	}
	t.master.wait()
	t.mu.Lock()
	t.exited = true
	close(t.done)
	t.notify()
	t.mu.Unlock()
}

func (t *terminal) writePTY() {
	for {
		select {
		case input := <-t.input:
			if _, err := io.WriteString(t.master, input); err != nil {
				return
			}
		case <-t.done:
			return
		}
	}
}

func (t *terminal) call(method string, raw json.RawMessage) (object, object) {
	var args struct {
		Data       string `json:"data"`
		Columns    uint16 `json:"columns"`
		Rows       uint16 `json:"rows"`
		CellWidth  uint16 `json:"cell_width_px"`
		CellHeight uint16 `json:"cell_height_px"`
		MaxBytes   int    `json:"max_bytes"`
		Offset     int    `json:"offset"`
		ID         uint64 `json:"id"`
	}
	if len(raw) != 0 && json.Unmarshal(raw, &args) != nil {
		return nil, failure(400, "bad_request", "invalid terminal arguments")
	}
	switch strings.TrimPrefix(method, terminalCreator+".") {
	case "write":
		return t.write(args.Data)
	case "size":
		t.mu.Lock()
		defer t.mu.Unlock()
		size := t.size
		return object{"rows": size.Rows, "columns": size.Columns, "cell_width_px": size.Width / size.Columns, "cell_height_px": size.Height / size.Rows}, nil
	case "resize":
		if args.Rows == 0 || args.Columns == 0 {
			return nil, failure(400, "bad_request", "rows and columns must be positive")
		}
		if args.CellWidth == 0 {
			args.CellWidth = 8
		}
		if args.CellHeight == 0 {
			args.CellHeight = 16
		}
		size := terminalSize{Rows: args.Rows, Columns: args.Columns,
			Width:  uint16(min(uint32(args.Columns)*uint32(args.CellWidth), 65535)),
			Height: uint16(min(uint32(args.Rows)*uint32(args.CellHeight), 65535))}
		if err := t.master.resize(size); err != nil {
			return nil, failure(409, "conflict", err.Error())
		}
		t.mu.Lock()
		t.size = size
		t.notify()
		t.mu.Unlock()
		return object{}, nil
	case "capture", "format":
		return t.capture(args.MaxBytes)
	case "blob_read":
		return t.readCapture(args.ID, args.Offset, args.MaxBytes)
	default:
		return nil, failure(404, "method_not_found", "unknown terminal method "+method)
	}
}

func (t *terminal) write(data string) (object, object) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.exited {
		return nil, failure(409, "conflict", "shell has exited")
	}
	if len(data) > 64<<10 {
		return nil, failure(413, "too_large", "terminal write is larger than 64 KiB")
	}
	select {
	case t.input <- data:
		return object{"bytes_written": len(data)}, nil
	default:
		return nil, failure(429, "busy", "terminal input queue is full")
	}
}

func (t *terminal) key(raw json.RawMessage) (object, object) {
	var key struct {
		Text, Key, Mods, Action string
		Codepoint               uint32 `json:"unshifted_codepoint"`
		Composing               bool
	}
	if json.Unmarshal(raw, &key) != nil {
		return nil, failure(400, "bad_request", "invalid key")
	}
	if key.Action == "release" || key.Composing {
		return object{}, nil
	}
	if strings.Contains(key.Mods, "ctrl") {
		if code := key.Codepoint; code >= 'a' && code <= 'z' {
			_, err := t.write(string(rune(code - 'a' + 1)))
			return object{}, err
		}
	}
	text := functionKey(key.Key, key.Mods)
	if text == "" {
		text = key.Text
	}
	if text == "" {
		text = map[string]string{"enter": "\r", "backspace": "\x7f", "tab": "\t", "escape": "\x1b",
			"arrow_up": "\x1b[A", "arrow_down": "\x1b[B", "arrow_right": "\x1b[C", "arrow_left": "\x1b[D",
			"home": "\x1b[H", "end": "\x1b[F", "delete": "\x1b[3~", "page_up": "\x1b[5~", "page_down": "\x1b[6~"}[key.Key]
	}
	if text == "" {
		return object{}, nil
	}
	_, err := t.write(text)
	return object{}, err
}

type ticket struct {
	session *session
	pane    *pane
	owner   *client
	expires time.Time
	nonce   uint64
}

func (s *server) issueTicket(c *client, sess *session, p *pane, nonce uint64) (object, object) {
	now := time.Now()
	for key, value := range s.tickets {
		if !now.Before(value.expires) || !s.clients[value.owner] {
			delete(s.tickets, key)
		}
	}
	if len(s.tickets) >= 256 {
		return nil, failure(429, "busy", "data ticket limit reached")
	}
	var key [16]byte
	secureRandom(key[:])
	if nonce == 0 {
		var bytes [8]byte
		secureRandom(bytes[:])
		nonce = binary.LittleEndian.Uint64(bytes[:]) | 1
	}
	s.tickets[key] = ticket{sess, p, c, now.Add(time.Minute), nonce}
	return object{"ticket": base64.RawURLEncoding.EncodeToString(key[:]), "expires_in_ms": 60000}, nil
}

func (s *server) data(w http.ResponseWriter, r *http.Request) {
	conn, err := upgrade(w, r, terminalProtocol)
	if err != nil {
		return
	}
	defer conn.Close()
	send := func(data []byte) error {
		_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
		return conn.WriteMessage(websocket.BinaryMessage, data)
	}
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	kind, hello, err := conn.ReadMessage()
	if err != nil {
		return
	}
	if kind == websocket.BinaryMessage && len(hello) == 25 && hello[0] == 2 {
		_ = send([]byte{0x82, 3})
		return
	}
	if kind != websocket.BinaryMessage || len(hello) != 17 || hello[0] != 1 {
		_ = send([]byte{0x82, 5})
		return
	}
	var key [16]byte
	copy(key[:], hello[1:])
	s.mu.Lock()
	tkt, ok := s.tickets[key]
	delete(s.tickets, key)
	ok = ok && time.Now().Before(tkt.expires) && s.clients[tkt.owner] && tkt.owner.attached[tkt.session.id]
	var hidden <-chan struct{}
	if ok {
		hidden = tkt.pane.hidden
	}
	s.mu.Unlock()
	if !ok {
		_ = send([]byte{0x82, 1})
		return
	}
	var welcome [32]byte
	welcome[0] = 0x81
	secureRandom(welcome[1:17])
	binary.LittleEndian.PutUint64(welcome[24:], tkt.nonce)
	if send(welcome[:]) != nil || send(blankSnapshot) != nil {
		return
	}

	_ = conn.SetReadDeadline(time.Time{})
	disconnected := make(chan struct{})
	go func() {
		defer close(disconnected)
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}()
	t := tkt.pane.terminal
	var next uint64
	var lastSize terminalSize
	first := true
	for {
		t.mu.Lock()
		if first {
			next, first = t.offset, false
		}
		if next < t.offset {
			t.mu.Unlock()
			return
		}
		output := append([]byte(nil), t.history[next-t.offset:]...)
		next += uint64(len(output))
		size, changed, exited := t.size, t.changed, t.exited
		t.mu.Unlock()
		if lastSize != size {
			message := fmt.Sprintf("\x1b_rex1;%d;{\"type\":\"resize\",\"cols\":%d,\"rows\":%d,\"cell_width_px\":%d,\"cell_height_px\":%d,\"owner\":null}\x1b\\",
				tkt.nonce, size.Columns, size.Rows, size.Width/size.Columns, size.Height/size.Rows)
			if send([]byte(message)) != nil {
				return
			}
			lastSize = size
		}
		if len(output) > 0 && send(output) != nil {
			return
		}
		if exited {
			_ = conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(4000, "terminal exited"), time.Now().Add(time.Second))
			return
		}
		select {
		case <-changed:
		case <-hidden:
			_ = conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(4000, "block closed"), time.Now().Add(time.Second))
			return
		case <-disconnected:
			return
		case <-s.done:
			return
		}
	}
}
