package agent

import (
	"context"
	"crypto/ed25519"
	"net"
	"os"
	"sync"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

type Server struct {
	keyring agent.Agent
	keys    []ssh.PublicKey
	mutex   sync.Mutex
	cleanup func()
}

func Start(path string, keys []ed25519.PrivateKey) (*Server, error) {
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	listener, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0o660); err != nil {
		listener.Close()
		return nil, err
	}

	keyring := agent.NewKeyring()
	server := &Server{keyring: keyring, cleanup: func() {}}
	if err := server.Sync(keys); err != nil {
		listener.Close()
		os.Remove(path)
		return nil, err
	}

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		<-ctx.Done()
		listener.Close()
	}()
	go func() {
		for {
			connection, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer connection.Close()
				_ = agent.ServeAgent(keyring, connection)
			}()
		}
	}()

	server.cleanup = func() {
		cancel()
		_ = listener.Close()
		_ = os.Remove(path)
	}
	return server, nil
}

func Serve(path string, keys []ed25519.PrivateKey) (func(), error) {
	server, err := Start(path, keys)
	if err != nil {
		return nil, err
	}
	return server.Close, nil
}

func (s *Server) Close() {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if s.cleanup != nil {
		s.cleanup()
		s.cleanup = nil
	}
}

// Sync replaces the served key set with the management keys this device holds.
func (s *Server) Sync(keys []ed25519.PrivateKey) error {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	added := make([]agent.AddedKey, 0, len(keys))
	for _, private := range keys {
		added = append(added, agent.AddedKey{
			PrivateKey: private,
			Comment:    "nix-connect management key",
		})
	}
	if err := s.keyring.RemoveAll(); err != nil {
		return err
	}
	for _, key := range added {
		if err := s.keyring.Add(key); err != nil {
			return err
		}
	}
	return nil
}
