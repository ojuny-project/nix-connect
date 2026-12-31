package remote

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"strings"
)

const (
	ClipboardOpGet    = "clipboard-get"
	ClipboardOpSet    = "clipboard-set"
	ClipboardOpPin    = "pin"
	ClipboardOpStatus = "status"
)

type SocketRequest struct {
	Op   string `json:"op"`
	Text string `json:"text,omitempty"`
	Pin  string `json:"pin,omitempty"`
}

type SocketResponse struct {
	Text      string `json:"text,omitempty"`
	Connected bool   `json:"connected,omitempty"`
	Error     string `json:"error,omitempty"`
}

func ExchangeClipboard(request SocketRequest, write func(SocketRequest) error, read func() (SocketResponse, error)) (SocketResponse, error) {
	if write == nil || read == nil {
		return SocketResponse{}, errors.New("remote: clipboard transport is not available")
	}
	if err := write(request); err != nil {
		return SocketResponse{}, err
	}
	return read()
}

func ClipHash(text string) [32]byte {
	return sha256.Sum256([]byte(text))
}

func SameClip(a, b [32]byte) bool {
	return a == b
}

func EncodeSocket(value any) ([]byte, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

func DecodeSocket(reader io.Reader, value any) error {
	decoder := json.NewDecoder(io.LimitReader(reader, MaxClipboardBytes+4096))
	return decoder.Decode(value)
}

func TrimClipboard(text string) string {
	return strings.TrimRight(text, "\x00")
}
