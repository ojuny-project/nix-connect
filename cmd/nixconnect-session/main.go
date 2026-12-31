package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/ojuny-project/nix-connect/internal/remote"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "nixconnect-session:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: nixconnect-session sunshine|moonlight [options]")
	}
	switch args[0] {
	case "sunshine":
		return runSunshine(args[1:])
	case "moonlight":
		return runMoonlight(args[1:])
	default:
		return fmt.Errorf("unknown session mode %q", args[0])
	}
}

type socketServer struct {
	path     string
	listener net.Listener
	mutex    sync.Mutex
	closed   bool
}

func startSocket(path string, handler func(remote.SocketRequest) remote.SocketResponse) (*socketServer, error) {
	if path == "" {
		return nil, errors.New("session helper: a socket path is required")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	_ = os.Remove(path)
	listener, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		listener.Close()
		return nil, err
	}
	server := &socketServer{path: path, listener: listener}
	go func() {
		for {
			connection, err := listener.Accept()
			if err != nil {
				return
			}
			go handleSocketConnection(connection, handler)
		}
	}()
	return server, nil
}

func handleSocketConnection(connection net.Conn, handler func(remote.SocketRequest) remote.SocketResponse) {
	defer connection.Close()
	_ = connection.SetDeadline(time.Now().Add(5 * time.Second))
	reader := bufio.NewReader(connection)
	var request remote.SocketRequest
	if err := remote.DecodeSocket(reader, &request); err != nil {
		return
	}
	response := handler(request)
	data, err := remote.EncodeSocket(response)
	if err != nil {
		return
	}
	_, _ = connection.Write(data)
}

func (s *socketServer) Close() {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if s == nil || s.closed {
		return
	}
	s.closed = true
	_ = s.listener.Close()
	_ = os.Remove(s.path)
}

func contextWithSignals() (done chan struct{}, stop func()) {
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	done = make(chan struct{})
	go func() {
		<-signals
		close(done)
	}()
	return done, func() { signal.Stop(signals) }
}

func stringFlag(value, fallback string) string {
	if value != "" {
		return value
	}
	return fallback
}

func flagSet(name string) *flag.FlagSet {
	set := flag.NewFlagSet(name, flag.ContinueOnError)
	set.SetOutput(os.Stderr)
	return set
}
