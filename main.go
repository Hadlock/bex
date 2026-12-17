package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"syscall"
	"time"
)

const version = "0.3.0-bex"
const minAPIRevision = 19
const apiRevision = 23

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "bex:", err)
		os.Exit(1)
	}
}

func defaultSocket() (string, error) {
	home, err := os.UserHomeDir()
	return filepath.Join(home, ".bex", "server.sock"), err
}

func run(args []string) error {
	socket, err := defaultSocket()
	if err != nil {
		return err
	}
	switch {
	case len(args) > 0 && args[0] == "version":
		fmt.Printf("rex %s\napi: revision %d\n", version, apiRevision)
		return nil
	case len(args) >= 2 && args[0] == "__internal" && args[1] == "dial-stdio":
		if len(args) > 3 {
			return errors.New("usage: bex __internal dial-stdio [SOCKET]")
		}
		if len(args) == 3 {
			return bridge(args[2])
		}
		if err := ensureServer(socket); err != nil {
			return err
		}
		return bridge(socket)
	case len(args) >= 2 && args[0] == "server":
		command := args[1]
		options := flag.NewFlagSet(command, flag.ContinueOnError)
		options.StringVar(&socket, "listen", socket, "absolute Unix socket path")
		asJSON := options.Bool("json", false, "print status as JSON")
		if err := options.Parse(args[2:]); err != nil {
			return err
		}
		if options.NArg() != 0 || !filepath.IsAbs(socket) {
			return errors.New("expected an absolute Unix socket path")
		}
		switch command {
		case "run":
			return serve(socket)
		case "start":
			if err := ensureServer(socket); err != nil {
				return err
			}
			return printStatus(socket, *asJSON)
		case "status":
			return printStatus(socket, *asJSON)
		}
	}
	return errors.New("usage: bex version | server run | server start | server status")
}

func printStatus(socket string, asJSON bool) error {
	transport := &http.Transport{Dial: func(_, _ string) (net.Conn, error) {
		return net.DialTimeout("unix", socket, time.Second)
	}}
	defer transport.CloseIdleConnections()
	client := http.Client{Transport: transport, Timeout: 8 * time.Second}
	response, err := client.Get("http://localhost/bex/status")
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("server status: %s", response.Status)
	}
	if asJSON {
		_, err = io.Copy(os.Stdout, response.Body)
		return err
	}
	fmt.Println("Bex listening on", socket)
	return nil
}

func privateDirectory(socket string) error {
	dir := filepath.Dir(socket)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return fmt.Errorf("socket directory must be private (0700): %s", dir)
	}
	if stat, ok := info.Sys().(*syscall.Stat_t); !ok || int(stat.Uid) != os.Geteuid() {
		return fmt.Errorf("socket directory must belong to the current user: %s", dir)
	}
	return nil
}

func ensureServer(socket string) error {
	if conn, err := net.DialTimeout("unix", socket, time.Second); err == nil {
		return conn.Close()
	}
	if err := privateDirectory(socket); err != nil {
		return err
	}
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	// Absolute argv[0] also works when a Rex client finds the rex compatibility name.
	command := exec.Command(executable, "server", "run", "--listen", socket)
	log, err := os.OpenFile(filepath.Join(filepath.Dir(socket), "server.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return err
	}
	defer log.Close()
	command.Stdout, command.Stderr = log, log
	command.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := command.Start(); err != nil {
		return err
	}
	if err := command.Process.Release(); err != nil {
		return err
	}
	for range 100 {
		if conn, err := net.DialTimeout("unix", socket, 100*time.Millisecond); err == nil {
			return conn.Close()
		}
		time.Sleep(25 * time.Millisecond)
	}
	return fmt.Errorf("server did not start at %s; check %s", socket, log.Name())
}

func bridge(socket string) error {
	conn, err := net.Dial("unix", socket)
	if err != nil {
		return err
	}
	defer conn.Close()
	go func() {
		_, _ = io.Copy(conn, os.Stdin)
		_ = conn.(*net.UnixConn).CloseWrite()
	}()
	_, err = io.Copy(os.Stdout, conn)
	return err
}

func serve(socket string) error {
	if err := privateDirectory(socket); err != nil {
		return err
	}
	// Serialize stale socket recovery and daemon startup across SSH connections.
	lock, err := os.OpenFile(socket+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return fmt.Errorf("another server owns %s: %w", socket, err)
	}
	if info, err := os.Lstat(socket); err == nil {
		if info.Mode()&os.ModeSocket == 0 {
			return fmt.Errorf("refusing to replace %s", socket)
		}
		if conn, err := net.DialTimeout("unix", socket, time.Second); err == nil {
			conn.Close()
			return fmt.Errorf("socket is already listening: %s", socket)
		}
		if err := os.Remove(socket); err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		return err
	}
	defer listener.Close()
	if err := os.Chmod(socket, 0600); err != nil {
		return err
	}

	s := newServer(socket)
	httpServer := &http.Server{Handler: httpMux(s), ReadHeaderTimeout: 5 * time.Second, MaxHeaderBytes: 8192}
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGTERM, syscall.SIGINT)
	defer signal.Stop(signals)
	go func() {
		<-signals
		_ = httpServer.Close()
	}()
	err = httpServer.Serve(listener)
	s.close()
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func httpMux(s *server) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/control", s.control)
	mux.HandleFunc("GET /api/data", s.data)
	mux.HandleFunc("GET /bex/status", func(w http.ResponseWriter, _ *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(s.status())
	})
	return mux
}

func versionInfo() object {
	return object{"rex_version": version, "platform": runtime.GOOS + "_" + runtime.GOARCH, "api_revision": apiRevision}
}
