package main

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/gorilla/websocket"
)

type object map[string]any

const (
	controlProtocol   = "rex.control.v1"
	terminalProtocol  = "rex.data.terminal.v1"
	terminalCreator   = "com.superlogical.terminal"
	shellFlavor       = terminalCreator + ".shell"
	maxSessionWindows = 64
)

type client struct {
	id       string
	seq      uint64
	all      bool
	attached map[string]bool
	send     chan object
	conn     *websocket.Conn
}

func (c *client) enqueue(message object) {
	select {
	case c.send <- message:
	default:
		c.conn.Close()
	}
}

type server struct {
	mu                     sync.Mutex
	sessions               map[string]*session
	clients                map[*client]bool
	tickets                map[[16]byte]ticket
	resume                 map[string]*client
	undo                   []*heldClose
	socket, host, instance string
	started                time.Time
	done                   chan struct{}
}

func newServer(socket string) *server {
	return &server{
		sessions: make(map[string]*session), clients: make(map[*client]bool),
		tickets: make(map[[16]byte]ticket), resume: make(map[string]*client), socket: socket,
		host: uuid(), instance: uuid(), started: time.Now(),
		done: make(chan struct{}),
	}
}

func uuid() string {
	var raw [16]byte
	rand.Read(raw[:])
	raw[6] = raw[6]&0x0f | 0x40
	raw[8] = raw[8]&0x3f | 0x80
	text := hex.EncodeToString(raw[:])
	return text[:8] + "-" + text[8:12] + "-" + text[12:16] + "-" + text[16:20] + "-" + text[20:]
}

func (s *server) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	close(s.done)
	s.discardUndos(func(*heldClose) bool { return true })
	for c := range s.clients {
		c.conn.Close()
	}
	for _, sess := range s.sessions {
		sess.close()
	}
}

func (s *server) status() object {
	endpoint := "unix://" + s.socket
	return object{
		"pid": os.Getpid(), "instance_id": s.instance, "host_id": s.host,
		"started_at": s.started.UTC(), "endpoint": endpoint, "socket": s.socket,
		"rex_version": version, "exit_empty": false, "config": object{"generation": 1, "hash": ""},
		"session_count": len(s.sessions), "api_revision": apiRevision,
		"tailscale": object{"state": "disabled"},
		"listeners": []object{{"endpoint": endpoint, "addresses": []string{s.socket}, "transport": "unix", "admission": "peer_credentials", "primary": true}},
	}
}

func upgrade(w http.ResponseWriter, r *http.Request, protocol string) (*websocket.Conn, error) {
	for _, offered := range websocket.Subprotocols(r) {
		if offered == protocol {
			u := websocket.Upgrader{
				Subprotocols: []string{protocol},
				CheckOrigin:  func(r *http.Request) bool { return r.Header.Get("Origin") == "" },
			}
			conn, err := u.Upgrade(w, r, nil)
			if err == nil {
				conn.SetReadLimit(1 << 20)
			}
			return conn, err
		}
	}
	http.Error(w, "unsupported WebSocket subprotocol", http.StatusBadRequest)
	return nil, fmt.Errorf("missing WebSocket subprotocol %s", protocol)
}

func (s *server) control(w http.ResponseWriter, r *http.Request) {
	conn, err := upgrade(w, r, controlProtocol)
	if err != nil {
		return
	}
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	var hello struct {
		Type            string
		ProtocolVersion int    `json:"protocol_version"`
		Max             int    `json:"api_revision"`
		Min             int    `json:"api_min_revision"`
		Reconnect       string `json:"reconnect_token"`
	}
	if conn.ReadJSON(&hello) != nil || hello.Type != "hello" || (hello.ProtocolVersion != 0 && hello.ProtocolVersion != 1) ||
		hello.Min < 0 || hello.Min > hello.Max || hello.Min > apiRevision || hello.Max < minAPIRevision {
		return
	}
	_ = conn.SetReadDeadline(time.Time{})
	var entropy [16]byte
	rand.Read(entropy[:])
	token := base64.RawURLEncoding.EncodeToString(entropy[:])
	out := make(chan object, 128)

	s.mu.Lock()
	select {
	case <-s.done:
		s.mu.Unlock()
		return
	default:
	}
	c := s.resume[hello.Reconnect]
	resumed := c != nil
	if len(s.clients) >= 64 && (c == nil || c.conn == nil) {
		s.mu.Unlock()
		return
	}
	if c == nil {
		c = &client{id: "client:" + uuid(), attached: make(map[string]bool)}
	} else {
		delete(s.resume, hello.Reconnect)
		s.revokeTickets(nil, c, nil)
		if c.conn != nil {
			c.conn.Close()
			close(c.send)
		}
	}
	c.conn, c.send, c.seq = conn, out, 0
	s.clients[c] = true
	s.resume[token] = c
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if c.conn != conn {
			return
		}
		c.conn = nil
		delete(s.clients, c)
		close(out)
		s.revokeTickets(nil, c, nil)
		time.AfterFunc(time.Minute, func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			if s.resume[token] != c {
				return
			}
			delete(s.resume, token)
			s.discardUndos(func(item *heldClose) bool { return item.client == c })
		})
	}()

	_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	if err := conn.WriteJSON(object{
		"type": "welcome", "protocol": controlProtocol, "api_revision": min(hello.Max, apiRevision),
		"api_server_revision": apiRevision, "limits": object{"max_message_bytes": 1 << 20},
		"client": object{"id": c.id, "reconnect_token": token, "resumed": resumed},
	}); err != nil {
		return
	}
	go func() {
		for message := range out {
			_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if conn.WriteJSON(message) != nil {
				conn.Close()
				return
			}
		}
	}()
	for {
		var req struct {
			Type    string
			ID      json.RawMessage
			Method  string
			Payload json.RawMessage
		}
		if conn.ReadJSON(&req) != nil {
			return
		}
		if req.Type != "request" || len(req.ID) == 0 {
			return
		}
		s.mu.Lock()
		if c.conn != conn {
			s.mu.Unlock()
			return
		}
		response := object{"type": "response", "id": req.ID, "seq": c.seq}
		result, failure := s.call(c, req.Method, req.Payload)
		if failure == nil {
			response["payload"] = result
		} else {
			response["error"] = failure
		}
		c.enqueue(response)
		s.mu.Unlock()
	}
}

func failure(status int, code, message string) object {
	return object{"status": status, "code": code, "message": message}
}

func (s *server) emit(sessionID, name string, payload object, scoped bool) {
	event := object{"type": name, "payload": payload}
	if scoped {
		event = object{"type": "session_event", "payload": object{"session_id": sessionID, "event": event}}
	}
	for c := range s.clients {
		if c.all || (scoped && c.attached[sessionID]) {
			c.seq++
			c.enqueue(object{"type": "event", "seq": c.seq, "payload": event})
		}
	}
}

func (s *server) list() []object {
	sessions := make([]object, 0, len(s.sessions))
	for _, sess := range s.sessions {
		sessions = append(sessions, sess.summary())
	}
	return sessions
}

func (s *server) call(c *client, method string, payload json.RawMessage) (object, object) {
	var args struct {
		Preferred string    `json:"preferred_session_id"`
		AttachIDs *[]string `json:"attach_session_ids"`
		Event     struct {
			Type    string          `json:"type"`
			Payload json.RawMessage `json:"payload"`
		} `json:"event"`
		Key json.RawMessage `json:"key"`

		Session     string          `json:"session_id"`
		Block       string          `json:"block_id"`
		Label       string          `json:"label"`
		EventScope  string          `json:"event_scope"`
		DataRef     string          `json:"data_ref_id"`
		Subprotocol string          `json:"subprotocol"`
		Nonce       uint64          `json:"channel_nonce"`
		Method      string          `json:"method"`
		Args        json.RawMessage `json:"args"`
		Window      string          `json:"window_id"`
		WindowLabel string          `json:"window_label"`
		Anchor      string          `json:"anchor_id"`
		Direction   string          `json:"direction"`
		Side        string          `json:"side"`
		Ratio       *float64        `json:"ratio"`
		Undoable    bool            `json:"undoable"`
		UndoSeconds int             `json:"undoable_for_secs"`
		KeepLast    bool            `json:"keep_last"`
		Client      string          `json:"client_id"`
		Focus       *bool           `json:"focus"`
		Layout      shellLayout     `json:"layout"`
		Initial     []struct {
			Label       string      `json:"label"`
			WindowLabel string      `json:"window_label"`
			Layout      shellLayout `json:"layout"`
		} `json:"initial_windows"`
		DataTickets []struct {
			Creator  string `json:"creator_name"`
			DataRef  string `json:"data_ref_id"`
			Protocol string `json:"subprotocol"`
		} `json:"data_tickets"`
	}
	if len(payload) > 0 && json.Unmarshal(payload, &args) != nil {
		return nil, failure(400, "bad_request", "invalid request payload")
	}
	if args.UndoSeconds < 0 {
		return nil, failure(400, "bad_request", "invalid undo duration")
	}
	if args.Undoable && args.UndoSeconds == 0 {
		args.UndoSeconds = 30
	}
	switch method {
	case "server.status":
		return s.status(), nil
	case "server.version":
		return versionInfo(), nil
	case "target.resolve":
		return s.resolve(payload)
	case "client.undo_close":
		if args.Client != "" && args.Client != c.id {
			return nil, failure(400, "bad_request", "invalid client_id")
		}
		return s.undoClose(c)
	case "server.ping":
		return object{}, nil
	case "server.whoami":
		return object{"principal": object{"kind": "peer", "transport": "unix", "display": fmt.Sprintf("uid %d", os.Geteuid()), "uid": os.Geteuid()}, "account": os.Getenv("USER")}, nil
	case "client.keymap":
		return object{"bindings": []object{}, "diagnostics": []object{}, "actions": []object{}, "config": s.status()["config"]}, nil
	case "block_creator.list":
		shell := object{"name": "shell", "flavor": shellFlavor, "title": "Shell", "options_schema": object{"type": "object"}}
		return object{"creators": []object{{"name": terminalCreator, "title": "Terminal", "host_id": s.host, "flavors": []object{shell}, "api": terminalAPI()}}}, nil
	case "client.list", "session.list_clients":
		return object{"clients": []object{}}, nil
	case "client.set_label", "client.set_script", "session.own_block", "session.disown_block":
		return object{}, nil
	case "session.list":
		return object{"sessions": s.list()}, nil
	case "session.attach_all":
		c.all = true
		return object{"sessions": s.list()}, nil
	case "session.create":
		if len(s.sessions) >= 64 {
			return nil, failure(409, "conflict", "session limit reached")
		}
		if len(args.Initial) > maxSessionWindows {
			return nil, failure(409, "conflict", "session window limit reached")
		}
		id := "session:" + uuid()
		label, ok := normalizeLabel(args.Label)
		if !ok {
			return nil, failure(400, "bad_request", "invalid session label")
		}
		defaultLabel := "Session " + id[len(id)-8:]
		if label == "" {
			label = defaultLabel
		}
		sess := &session{id: id, label: label, defaultLabel: defaultLabel}
		initial := make([]object, 0, len(args.Initial))
		for _, window := range args.Initial {
			label := window.Label
			if window.WindowLabel != "" {
				label = window.WindowLabel
			}
			w, err := sess.openWindow(window.Layout, label, false)
			if err != nil {
				sess.close()
				return nil, err
			}
			initial = append(initial, w.created(sess.revision))
		}
		s.sessions[id] = sess
		s.emit(id, "session_created", object{"session": sess.summary()}, false)
		return object{"session_id": id, "initial_windows": initial}, nil
	case "session.bootstrap":
		if args.EventScope != "session" && args.EventScope != "all" {
			return nil, failure(400, "bad_request", "expected session or all event scope")
		}
		c.all = true
		attached := []object{}
		tickets := []object{}
		add := func(sess *session) (object, object) {
			c.attached[sess.id] = true
			for _, request := range args.DataTickets {
				if request.Creator != terminalCreator || request.DataRef != "terminal" || (request.Protocol != "" && request.Protocol != terminalProtocol) {
					continue
				}
				for _, w := range sess.windows {
					for _, p := range w.root.blocks() {
						value, err := s.issueTicket(c, sess, p, 0)
						if err != nil {
							return nil, err
						}
						value["session_id"], value["block_id"] = sess.id, p.id
						value["data_ref_id"], value["subprotocol"] = "terminal", terminalProtocol
						tickets = append(tickets, value)
					}
				}
			}
			return object{"session": sess.summary(), "view": sess.view(s.host)}, nil
		}
		result := object{"client_id": c.id, "server_status": s.status(), "attach_all": object{"sessions": s.list()}, "selected_session": nil}
		if args.AttachIDs == nil {
			selected := s.sessions[args.Preferred]
			if selected == nil {
				for _, sess := range s.sessions {
					selected = sess
					break
				}
			}
			if selected != nil {
				value, err := add(selected)
				if err != nil {
					return nil, err
				}
				result["selected_session"] = value
			}
		} else {
			seen := map[string]bool{}
			for _, id := range *args.AttachIDs {
				if sess := s.sessions[id]; sess != nil && !seen[id] {
					seen[id] = true
					value, err := add(sess)
					if err != nil {
						return nil, err
					}
					attached = append(attached, value)
				}
			}
			result["attached_sessions"] = attached
		}
		result["data_tickets"] = tickets
		return result, nil
	}
	sess := s.sessions[args.Session]
	switch method {
	case "session.attach", "session.detach", "session.view", "session.destroy", "session.set_label", "session.set_window_label", "session.describe_block", "session.new_window", "session.new_split", "session.close_window", "session.focus_window", "session.focus_block", "client.key",
		"data.connect", "block.method", "block.event", "block.close", terminalCreator + ".write", terminalCreator + ".resize", terminalCreator + ".capture", terminalCreator + ".format", terminalCreator + ".blob_read":
		if sess == nil {
			return nil, failure(404, "not_found", "session not found")
		}
	default:
		return nil, failure(404, "method_not_found", "unknown method "+method)
	}
	switch method {
	case "session.attach":
		c.attached[sess.id] = true
		return object{"client_id": c.id, "view": sess.view(s.host)}, nil
	case "session.detach":
		delete(c.attached, sess.id)
		s.revokeTickets(sess, c, nil)
		s.discardUndos(func(u *heldClose) bool { return u.client == c && u.session == sess })
		return object{}, nil
	}
	if !c.attached[sess.id] && (!c.all || method == "data.connect") {
		return nil, failure(409, "conflict", "attach to the session first")
	}
	switch method {
	case "session.view":
		return sess.view(s.host), nil
	case "session.new_window":
		previous := sess.active
		w, err := sess.openWindow(args.Layout, args.WindowLabel, args.Focus == nil || *args.Focus)
		if err != nil {
			return nil, err
		}
		s.emit(sess.id, "window_created", object{"window_id": w.id, "label": w.label}, true)
		s.activeWindowChanged(sess, previous)
		s.viewChanged(sess)
		return w.created(sess.revision), nil
	case "session.new_split":
		return s.split(sess, args.Window, args.Anchor, args.Direction, args.Side, args.Ratio, args.Layout, args.Focus != nil && *args.Focus)
	case "session.close_window":
		w := sess.active
		if args.Window != "" {
			w = sess.windowByID(args.Window)
			if w == nil {
				return nil, failure(404, "not_found", "window not found")
			}
		}
		if w == nil {
			return nil, failure(409, "conflict", "session has no active window")
		}
		return s.closeWindow(c, sess, w, args.UndoSeconds), nil
	case "session.focus_window", "session.focus_block":
		w := sess.windowByID(args.Window)
		var p *pane
		if method == "session.focus_block" {
			w, p = sess.block(args.Block)
		}
		if w == nil {
			return nil, failure(404, "not_found", "window or block not found")
		}
		if w != sess.active || (p != nil && p != w.focused) {
			previous := sess.active
			sess.active = w
			if p != nil {
				w.focused = p
			}
			sess.revision++
			s.activeWindowChanged(sess, previous)
			s.viewChanged(sess)
		}
		return object{"revision": sess.revision}, nil
	case "session.destroy":
		s.destroySession(c, sess, args.UndoSeconds)
		return object{}, nil
	case "session.set_label", "session.set_window_label":
		label, ok := normalizeLabel(args.Label)
		if !ok {
			return nil, failure(400, "bad_request", "invalid label")
		}
		event, target, details := "session_label_changed", &sess.label, object{}
		if method == "session.set_window_label" {
			w := sess.windowByID(args.Window)
			if w == nil {
				return nil, failure(404, "not_found", "window not found")
			}
			event, target, details = "window_label_changed", &w.label, object{"window_id": w.id}
			if label == "" {
				label = w.defaultLabel()
			}
		} else if label == "" {
			label = sess.defaultLabel
		}
		if *target != label {
			*target = label
			sess.revision++
			details["label"] = label
			s.emit(sess.id, event, details, true)
			s.viewChanged(sess)
		}
		return object{"revision": sess.revision}, nil
	}
	w, p := sess.block(args.Block)
	if method == "client.key" && args.Block == "" {
		w = sess.active
		if w == nil {
			return object{"handled": false}, nil
		}
		p = w.focused
	}
	if method == "block.close" {
		if (args.Block == "") == (args.Window == "") {
			return nil, failure(400, "bad_request", "expected block_id or window_id")
		}
		if args.Window != "" {
			w = sess.windowByID(args.Window)
			if w != nil {
				p = w.focused
			}
		}
	}
	if p == nil {
		return nil, failure(404, "not_found", "terminal block not found")
	}
	switch method {
	case "data.connect":
		if args.DataRef != "terminal" || (args.Subprotocol != "" && args.Subprotocol != terminalProtocol) {
			return nil, failure(400, "bad_request", "unsupported data source or subprotocol")
		}
		return s.issueTicket(c, sess, p, args.Nonce)
	case "block.close":
		if w.root.block != nil && args.KeepLast {
			return nil, failure(400, "bad_request", "window must keep its last pane")
		}
		return s.closeBlock(c, sess, w, p, args.UndoSeconds), nil
	case "session.describe_block":
		block := p.info(s.host)
		block["placement"], block["window_id"] = "placed", w.id
		return object{"block": block, "api": terminalAPI()}, nil
	case "client.key":
		_, err := p.terminal.key(args.Key)
		return object{"handled": false}, err
	case "block.event":
		switch args.Event.Type {
		case "key":
			return p.terminal.key(args.Event.Payload)
		case "paste":
			var paste struct{ Text string }
			if json.Unmarshal(args.Event.Payload, &paste) != nil {
				return nil, failure(400, "bad_request", "invalid paste")
			}
			_, err := p.terminal.write(paste.Text)
			return object{}, err
		case "focus", "mouse", "wheel":
			return object{}, nil
		default:
			return nil, failure(400, "bad_request", "unknown block event")
		}
	case "block.method":
		method = args.Method
	}
	return p.terminal.call(method, args.Args)
}

func newCommand(options launchOptions) *exec.Cmd {
	argv := options.Command
	if len(argv) == 0 {
		shell := os.Getenv("SHELL")
		if shell == "" {
			shell = "/bin/sh"
		}
		argv = []string{shell, "-i"}
	}
	command := exec.Command(argv[0], argv[1:]...)
	command.Dir = options.Cwd
	if command.Dir == "" {
		command.Dir, _ = os.UserHomeDir()
	}
	command.Env = append(os.Environ(), "TERM=xterm-256color", "COLORTERM=truecolor")
	for name, value := range options.Env {
		if name != "" && !strings.Contains(name, "=") {
			command.Env = append(command.Env, name+"="+value)
		}
	}
	return command
}

func terminalAPI() object {
	schema := object{"type": "object"}
	methods := object{}
	for _, name := range []string{"write", "resize", "format", "size", "blob_read"} {
		methods[name] = object{"input_schema": schema, "output_schema": schema}
	}
	return object{"methods": methods, "events": object{}}
}

func (s *server) viewChanged(sess *session) {
	s.emit(sess.id, "session_view_changed", object{"revision": sess.revision}, true)
}

func (s *server) activeWindowChanged(sess *session, previous *window) {
	if sess.active == previous {
		return
	}
	payload := object{}
	if sess.active != nil {
		payload["window_id"] = sess.active.id
	}
	s.emit(sess.id, "active_window_changed", payload, true)
}

func normalizeLabel(value string) (string, bool) {
	value = strings.TrimSpace(value)
	return value, utf8.RuneCountInString(value) <= 128 && strings.IndexFunc(value, unicode.IsControl) < 0
}
