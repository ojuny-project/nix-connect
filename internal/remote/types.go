package remote

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	RoleServer = "server"
	RoleClient = "client"

	StateStarting         = "starting"
	StateAwaitingApproval = "awaiting_approval"
	StateWaitingPairing   = "waiting_pairing"
	StateConnected        = "connected"
	StateStopping         = "stopping"
	StateEnded            = "ended"
	StateFailed           = "failed"

	BasePort          = 47989
	WebUIPort         = BasePort + 1
	MaxClipboardBytes = 32755
	DefaultApp        = "Desktop"
	DefaultIdle       = 120
)

// IPv4 and IPv6 port families for the standard Sunshine base port.
var (
	TCPPorts  = []int{BasePort - 5, BasePort, BasePort + 21, WebUIPort}
	UDPPorts  = []int{BasePort + 9, BasePort + 10, BasePort + 11, BasePort + 13, BasePort + 21}
	StreamTCP = []int{BasePort - 5, BasePort, BasePort + 21}
	StreamUDP = []int{BasePort + 9, BasePort + 10, BasePort + 11, BasePort + 13, BasePort + 21}
)

type Session struct {
	SessionID     string    `json:"sessionId"`
	Role          string    `json:"role,omitempty"`
	State         string    `json:"state,omitempty"`
	Account       string    `json:"account,omitempty"`
	PeerID        string    `json:"peerId,omitempty"`
	PeerAddress   string    `json:"peerAddress,omitempty"`
	ServerAddress string    `json:"serverAddress,omitempty"`
	Port          int       `json:"port,omitempty"`
	App           string    `json:"app,omitempty"`
	Connected     bool      `json:"connected"`
	StartedAt     time.Time `json:"startedAt,omitempty"`
	IdleDeadline  time.Time `json:"idleDeadline,omitempty"`
	Error         string    `json:"error,omitempty"`
}

type Request struct {
	SessionID string `json:"sessionId"`
	Pin       string `json:"pin"`
}

type CastRequest struct {
	SessionID string `json:"sessionId"`
	Pin       string `json:"pin"`
	Host      string `json:"host"`
	Port      int    `json:"port,omitempty"`
	App       string `json:"app,omitempty"`
}

type Clipboard struct {
	SessionID string `json:"sessionId,omitempty"`
	Text      string `json:"text"`
}

func ValidateSessionID(value string) error {
	if value == "" {
		return errors.New("remote: a session id is required")
	}
	if len(value) > 64 {
		return errors.New("remote: the session id is too long")
	}
	for _, character := range value {
		if (character >= 'a' && character <= 'z') || (character >= 'A' && character <= 'Z') ||
			(character >= '0' && character <= '9') || character == '-' || character == '_' {
			continue
		}
		return errors.New("remote: the session id contains an invalid character")
	}
	return nil
}

func ValidatePin(value string) error {
	if len(value) != 4 {
		return errors.New("remote: the pairing pin must be four digits")
	}
	for _, character := range value {
		if character < '0' || character > '9' {
			return errors.New("remote: the pairing pin must be four digits")
		}
	}
	return nil
}

func ValidateRequest(request Request) error {
	if err := ValidateSessionID(request.SessionID); err != nil {
		return err
	}
	return ValidatePin(request.Pin)
}

func ValidateCastRequest(request CastRequest) error {
	if err := ValidateRequest(Request{SessionID: request.SessionID, Pin: request.Pin}); err != nil {
		return err
	}
	if strings.TrimSpace(request.Host) == "" {
		return errors.New("remote: a server address is required")
	}
	if request.Port != 0 && request.Port != BasePort {
		return errors.New("remote: only the standard Sunshine base port is supported")
	}
	if request.App != "" && len(request.App) > 128 {
		return errors.New("remote: the app name is too long")
	}
	return nil
}

func ValidateClipboardText(text string) error {
	if !utf8.ValidString(text) {
		return errors.New("remote: clipboard text must be UTF-8")
	}
	if len(text) > MaxClipboardBytes {
		return fmt.Errorf("remote: clipboard text exceeds %d bytes", MaxClipboardBytes)
	}
	if strings.ContainsRune(text, 0) {
		return errors.New("remote: clipboard text contains a NUL byte")
	}
	return nil
}

func ValidState(value string) bool {
	switch value {
	case StateStarting, StateAwaitingApproval, StateWaitingPairing, StateConnected, StateStopping, StateEnded, StateFailed:
		return true
	}
	return false
}

func CanTransition(from, to string) bool {
	if from == "" {
		return to == StateStarting || to == StateAwaitingApproval
	}
	if from == to {
		return true
	}
	switch from {
	case StateStarting:
		return to == StateAwaitingApproval || to == StateWaitingPairing || to == StateConnected || to == StateFailed || to == StateStopping || to == StateEnded
	case StateAwaitingApproval:
		return to == StateStarting || to == StateWaitingPairing || to == StateFailed || to == StateStopping || to == StateEnded
	case StateWaitingPairing:
		return to == StateConnected || to == StateFailed || to == StateStopping || to == StateEnded
	case StateConnected:
		return to == StateStopping || to == StateEnded || to == StateFailed
	case StateStopping:
		return to == StateEnded || to == StateFailed
	}
	return false
}

func (s *Session) SetState(state string) error {
	if !ValidState(state) || !CanTransition(s.State, state) {
		return fmt.Errorf("remote: invalid session transition %q to %q", s.State, state)
	}
	s.State = state
	return nil
}

func (s *Session) Active() bool {
	switch s.State {
	case StateStarting, StateAwaitingApproval, StateWaitingPairing, StateConnected, StateStopping:
		return true
	}
	return false
}
