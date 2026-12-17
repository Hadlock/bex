//go:build chanix_rv32_probe

package main

import (
	"bufio"
	"bytes"
	"net"
	"net/http"
	"time"

	"github.com/gorilla/websocket"
)

type connection struct {
	input  *bytes.Reader
	output bytes.Buffer
}

func (c *connection) Read(b []byte) (int, error)       { return c.input.Read(b) }
func (c *connection) Write(b []byte) (int, error)      { return c.output.Write(b) }
func (c *connection) Close() error                     { return nil }
func (c *connection) LocalAddr() net.Addr              { return nil }
func (c *connection) RemoteAddr() net.Addr             { return nil }
func (c *connection) SetDeadline(time.Time) error      { return nil }
func (c *connection) SetReadDeadline(time.Time) error  { return nil }
func (c *connection) SetWriteDeadline(time.Time) error { return nil }

type response struct {
	connection *connection
	header     http.Header
}

func (r *response) Header() http.Header         { return r.header }
func (r *response) Write(b []byte) (int, error) { return r.connection.Write(b) }
func (r *response) WriteHeader(int)             {}
func (r *response) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return r.connection, bufio.NewReadWriter(bufio.NewReader(r.connection), bufio.NewWriter(r.connection)), nil
}

func main() {
	const protocol = "rex.control.v1"
	payload := []byte{0, 10, 128, 255}
	key := [4]byte{19, 54, 11, 93}
	frame := []byte{0x82, 0x84, key[0], key[1], key[2], key[3]}
	for i, b := range payload {
		frame = append(frame, b^key[i])
	}
	c := &connection{input: bytes.NewReader(frame)}
	req := &http.Request{Method: "GET", Header: http.Header{
		"Connection":             {"Upgrade"},
		"Upgrade":                {"websocket"},
		"Sec-Websocket-Version":  {"13"},
		"Sec-Websocket-Key":      {"dGhlIHNhbXBsZSBub25jZQ=="},
		"Sec-Websocket-Protocol": {protocol},
	}}
	upgrader := websocket.Upgrader{Subprotocols: []string{protocol}}
	ws, err := upgrader.Upgrade(&response{connection: c, header: make(http.Header)}, req, nil)
	if err != nil {
		panic(err.Error())
	}
	kind, received, err := ws.ReadMessage()
	if err != nil || kind != websocket.BinaryMessage || !bytes.Equal(received, payload) {
		panic("bad WebSocket frame")
	}
	if ws.WriteMessage(kind, payload) != nil {
		panic("failed WebSocket write")
	}
	if !bytes.HasPrefix(c.output.Bytes(), []byte("HTTP/1.1 101")) ||
		!bytes.HasSuffix(c.output.Bytes(), append([]byte{0x82, 4}, payload...)) {
		panic("bad WebSocket response")
	}
	println("RV32_WEBSOCKET_SERVER_OK")
}
