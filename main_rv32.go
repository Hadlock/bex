//go:build bex_rv32 && tinygo

package main

import (
	"fmt"
	"net/http"
	"time"
)

func chanixArgs() []string

func main() {
	args := chanixArgs()
	if len(args) == 2 && args[1] == "version" {
		println("rex " + version)
		return
	}
	if len(args) != 3 || args[1] != "server" || args[2] != "run" {
		println("usage: bex version | bex server run")
		return
	}
	if err := serveRV32(); err != nil {
		println("bex: " + err.Error())
	}
}

func serveRV32() error {
	listener, err := rvListenBex()
	if err != nil {
		return fmt.Errorf("listen on %s: %w", rvEndpoint, err)
	}
	defer listener.Close()
	s := newServer(rvEndpoint.String())
	defer s.close()
	server := &http.Server{Handler: httpMux(s), ReadHeaderTimeout: 5 * time.Second, MaxHeaderBytes: 8192}
	return server.Serve(listener)
}

func versionInfo() object {
	return object{"rex_version": version, "platform": "systema_riscv32", "api_revision": apiRevision}
}
