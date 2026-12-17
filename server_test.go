//go:build linux && !systema

package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestShellSurvivesClientDisconnect(t *testing.T) {
	s := newServer("test.sock")
	defer s.close()
	httpServer := httptest.NewServer(httpMux(s))
	defer httpServer.Close()

	dial := func(path, protocol string) *websocket.Conn {
		t.Helper()
		d := websocket.Dialer{Subprotocols: []string{protocol}, HandshakeTimeout: time.Second}
		conn, _, err := d.Dial("ws"+strings.TrimPrefix(httpServer.URL, "http")+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { conn.Close() })
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		return conn
	}
	recv := func(conn *websocket.Conn) object {
		t.Helper()
		var response object
		if err := conn.ReadJSON(&response); err != nil {
			t.Fatal(err)
		}
		return response
	}
	send := func(conn *websocket.Conn, message object) {
		t.Helper()
		if err := conn.WriteJSON(message); err != nil {
			t.Fatal(err)
		}
	}
	control := func(token string) (*websocket.Conn, object) {
		t.Helper()
		conn := dial("/api/control", controlProtocol)
		hello := object{"type": "hello", "api_revision": 23, "api_min_revision": 19}
		if token != "" {
			hello["reconnect_token"] = token
		}
		send(conn, hello)
		welcome := recv(conn)
		if welcome["type"] != "welcome" {
			t.Fatalf("welcome: %v", welcome)
		}
		return conn, welcome["client"].(map[string]any)
	}
	rpc := func(conn *websocket.Conn, name string, payload object) object {
		t.Helper()
		send(conn, object{"type": "request", "id": "request", "method": name, "payload": payload})
		for {
			res := recv(conn)
			if res["type"] == "event" {
				continue
			}
			if res["error"] != nil {
				t.Fatalf("%s: %v", name, res["error"])
			}
			return res["payload"].(map[string]any)
		}
	}

	first, identity := control("")
	created := rpc(first, "session.create", object{"label": "smoke", "initial_windows": []object{
		{"layout": object{"block": object{"flavor": shellFlavor, "options": object{"command": []string{"/bin/sh"}}}}},
	}})
	sessionID := created["session_id"]
	blockID := created["initial_windows"].([]any)[0].(map[string]any)["block_ids"].([]any)[0]
	rpc(first, "session.attach", object{"session_id": sessionID})
	first.Close()

	ctrl, restored := control(identity["reconnect_token"].(string))
	if restored["id"] != identity["id"] || restored["resumed"] != true {
		t.Fatalf("control client not restored: %v", restored)
	}
	detached := rpc(ctrl, "data.connect", object{"session_id": sessionID, "block_id": blockID, "data_ref_id": "terminal"})
	rpc(ctrl, "session.detach", object{"session_id": sessionID})
	invalid := dial("/api/data", terminalProtocol)
	oldKey, err := base64.RawURLEncoding.DecodeString(detached["ticket"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if err := invalid.WriteMessage(websocket.BinaryMessage, append([]byte{1}, oldKey...)); err != nil {
		t.Fatal(err)
	}
	if _, reply, err := invalid.ReadMessage(); err != nil || !bytes.Equal(reply, []byte{0x82, 1}) {
		t.Fatalf("detached ticket reply: %x, %v", reply, err)
	}
	rpc(ctrl, "session.attach", object{"session_id": sessionID})
	ticket := rpc(ctrl, "data.connect", object{"session_id": sessionID, "block_id": blockID, "data_ref_id": "terminal", "subprotocol": terminalProtocol})
	key, err := base64.RawURLEncoding.DecodeString(ticket["ticket"].(string))
	if err != nil {
		t.Fatal(err)
	}
	connectData := func() *websocket.Conn {
		t.Helper()
		conn := dial("/api/data", terminalProtocol)
		if err := conn.WriteMessage(websocket.BinaryMessage, append([]byte{1}, key...)); err != nil {
			t.Fatal(err)
		}
		return conn
	}
	stream := connectData()
	readData := func(conn *websocket.Conn) []byte {
		t.Helper()
		kind, payload, err := conn.ReadMessage()
		if err != nil || kind != websocket.BinaryMessage {
			t.Fatalf("binary frame %d: %v", kind, err)
		}
		return payload
	}
	if frame := readData(stream); len(frame) != 32 || frame[0] != 0x81 {
		t.Fatalf("data welcome: %x", frame)
	}
	if frame := readData(stream); !bytes.HasPrefix(frame, []byte("GHOSTSNP")) {
		t.Fatalf("missing snapshot")
	}
	if frame := readData(connectData()); !bytes.Equal(frame, []byte{0x82, 1}) {
		t.Fatalf("ticket reuse: %x", frame)
	}

	blockCall := func(method string, args object) object {
		t.Helper()
		return rpc(ctrl, "block.method", object{"session_id": sessionID, "block_id": blockID, "method": method, "args": args})
	}
	blockCall("resize", object{"rows": 31, "columns": 91})
	command := "printf '\\102\\105\\130_OK '; stty size\n"
	blockCall("write", object{"data": command})
	var output []byte
	for !bytes.Contains(output, []byte("BEX_OK 31 91")) {
		output = append(output, readData(stream)...)
	}
	rpc(ctrl, "session.destroy", object{"session_id": sessionID})
	if sessions := rpc(ctrl, "session.list", object{})["sessions"].([]any); len(sessions) != 0 {
		t.Fatalf("session still listed: %v", sessions)
	}
}

func TestSessionSupportsAtLeast32Tabs(t *testing.T) {
	s := newServer("test.sock")
	defer s.close()
	c := &client{id: "test", attached: make(map[string]bool), send: make(chan object, 256)}
	s.clients[c] = true
	defer delete(s.clients, c)

	call := func(method string, payload object) object {
		t.Helper()
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		result, failure := s.call(c, method, raw)
		if failure != nil {
			t.Fatalf("%s: %v", method, failure)
		}
		return result
	}

	layout := object{"block": object{"flavor": shellFlavor, "options": object{"command": []string{"/bin/sh"}}}}
	created := call("session.create", object{"initial_windows": []object{{"layout": layout}, {"layout": layout}}})
	id := created["session_id"]
	call("session.attach", object{"session_id": id})
	for range 30 {
		call("session.new_window", object{"session_id": id, "layout": layout})
	}
	view := call("session.view", object{"session_id": id})
	windows := view["windows"].([]object)
	if len(windows) != 32 || view["active_window_id"] != windows[31]["window_id"] {
		t.Fatalf("expected 32 tabs with the newest active, got %v", view)
	}

	resolution := call("target.resolve", object{"queries": []string{"2"}, "kinds": []string{"window"}, "scope": object{"session": id}})
	if result := resolution["results"].([]object)[0]; result["status"] != "resolved" || result["target"].(object)["window_id"] != windows[1]["window_id"] {
		t.Fatalf("window ordinal resolution: %v", result)
	}

	bootstrap := call("session.bootstrap", object{"event_scope": "session", "preferred_session_id": id,
		"data_tickets": []object{{"creator_name": terminalCreator, "data_ref_id": "terminal", "subprotocol": terminalProtocol}}})
	tickets := bootstrap["data_tickets"].([]object)
	if len(tickets) != 32 {
		t.Fatalf("got %d terminal tickets for 32 tabs", len(tickets))
	}
	for i, ticket := range tickets {
		if ticket["block_id"] != windows[i]["focused_block_id"] {
			t.Fatalf("ticket %d targets the wrong tab: %v", i, ticket)
		}
	}

	first, second := windows[0]["window_id"], windows[1]["window_id"]
	call("session.focus_window", object{"session_id": id, "window_id": second})
	call("session.close_window", object{"session_id": id, "window_id": first})
	view = call("session.view", object{"session_id": id})
	if len(view["windows"].([]object)) != 31 || view["active_window_id"] != second {
		t.Fatalf("closing a background tab disturbed the active tab: %v", view)
	}
	if len(s.tickets) != 31 {
		t.Fatalf("closing a tab left a stale terminal ticket")
	}
}

func TestSplitCloseUndoAndRename(t *testing.T) {
	s := newServer("test.sock")
	defer s.close()
	c := &client{id: "test", attached: make(map[string]bool), send: make(chan object, 64)}
	s.clients[c] = true
	defer delete(s.clients, c)
	call := func(method string, payload object) object {
		t.Helper()
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		result, failure := s.call(c, method, raw)
		if failure != nil {
			t.Fatalf("%s: %v", method, failure)
		}
		return result
	}
	layout := object{"block": object{"flavor": shellFlavor, "options": object{"command": []string{"/bin/sh"}}}}
	created := call("session.create", object{"label": "original", "initial_windows": []object{{"layout": layout}}})
	id := created["session_id"]
	result := created["initial_windows"].([]object)[0]
	window, first := result["window_id"], result["block_ids"].([]string)[0]
	call("session.attach", object{"session_id": id})
	previousRevision := call("session.view", object{"session_id": id})["revision"].(int)
	rename := call("session.set_label", object{"session_id": id, "label": "work"})
	if rename["revision"].(int) != previousRevision+1 {
		t.Fatalf("session rename revision: %v", rename)
	}
	for _, want := range []string{"session_label_changed", "session_view_changed"} {
		message := <-c.send
		event := message["payload"].(object)["payload"].(object)["event"].(object)
		if event["type"] != want {
			t.Fatalf("expected %s, got %v", want, event)
		}
	}
	call("session.set_window_label", object{"session_id": id, "window_id": window, "label": "renamed"})
	split := call("session.new_split", object{"session_id": id, "anchor_id": first, "direction": "vertical", "side": "after", "ratio": .3, "layout": layout, "focus": true})
	second := split["block_ids"].([]string)[0]
	w, p := s.sessions[id.(string)].block(second)
	view := call("session.view", object{"session_id": id})
	visible := view["windows"].([]object)[0]
	if visible["focused_block_id"] != second || visible["label"] != "renamed" {
		t.Fatalf("split and tab name: %v", visible)
	}

	secondTerminal := p.terminal
	oldHidden := p.hidden
	call("block.close", object{"session_id": id, "block_id": second, "undoable_for_secs": 30})
	if _, hidden := s.sessions[id.(string)].block(second); hidden != nil {
		t.Fatal("closed split still visible")
	}
	select {
	case <-oldHidden:
	default:
		t.Fatal("old pane streams were not revoked")
	}
	call("client.undo_close", object{})
	if w.focused.id != second || w.focused.terminal != secondTerminal || w.root.key() != split["split_ids"].([]string)[0] {
		t.Fatal("undo did not restore the original split, focus, and process")
	}

	call("session.close_window", object{"session_id": id, "undoable_for_secs": 30})
	if s.sessions[id.(string)].active != nil {
		t.Fatal("closing the implicit active window left it visible")
	}
	call("client.undo_close", object{})
	if s.sessions[id.(string)].active != w {
		t.Fatal("undo did not restore the same window")
	}
	call("session.destroy", object{"session_id": id, "undoable_for_secs": 30})
	if s.sessions[id.(string)] != nil {
		t.Fatal("undoable destroy left the session visible")
	}
	call("client.undo_close", object{})
	if s.sessions[id.(string)].active != w || c.attached[id.(string)] {
		t.Fatal("session or attachment restored incorrectly")
	}

	other := call("session.create", object{"label": "another"})["session_id"]
	if other == id {
		t.Fatal("expected two different sessions")
	}
	resolution := call("target.resolve", object{"queries": []string{""}, "kinds": []string{"session"}, "context": object{"session_id": id}})
	match := resolution["results"].([]object)[0]
	if match["status"] != "resolved" || match["target"].(object)["session_id"] != id {
		t.Fatalf("session context: %v", match)
	}
}

func TestFunctionKeysAndCaptureChunks(t *testing.T) {
	tm := &terminal{input: make(chan string, 2), history: []byte("A\x1béZ")}
	if _, failure := tm.key(json.RawMessage(`{"action":"press","key":"f5"}`)); failure != nil {
		t.Fatal(failure)
	}
	if _, failure := tm.key(json.RawMessage(`{"action":"press","key":"key_f2","mods":"shift+ctrl"}`)); failure != nil {
		t.Fatal(failure)
	}
	if got := <-tm.input; got != "\x1b[15~" {
		t.Fatalf("F5 sent %q", got)
	}
	if got := <-tm.input; got != "\x1b[1;6Q" {
		t.Fatalf("modified F2 sent %q", got)
	}
	prefix, failure := tm.capture(2)
	if failure != nil || prefix["content"] != "A" || prefix["eof"] != false {
		t.Fatalf("capture prefix: %v, %v", prefix, failure)
	}
	chunk, failure := tm.readCapture(prefix["id"].(uint64), 1, 8)
	if failure != nil || chunk["data"] != "\x1bé" || chunk["eof"] != false {
		t.Fatalf("capture continuation: %v, %v", chunk, failure)
	}
	last, failure := tm.readCapture(prefix["id"].(uint64), 4, 1)
	if failure != nil || last["data"] != "Z" || last["eof"] != true {
		t.Fatalf("capture tail: %v, %v", last, failure)
	}
}
