package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

type httpClientType struct {
	client *http.Client
}

func newHTTPClient() httpClientType {
	return httpClientType{client: &http.Client{
		Timeout: 20 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS12},
		},
	}}
}

type pairer struct {
	baseURL    string
	username   string
	password   string
	peer       string
	clientName string
	client     *httpClientType
}

type pairingRequest struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Address string `json:"address"`
}

func (p *pairer) loop(ctx context.Context, state *sunshineState) {
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			state.mutex.Lock()
			pin := state.pin
			paired := state.paired
			state.mutex.Unlock()
			if pin == "" || paired {
				continue
			}
			approved, err := p.approve(ctx, pin)
			if err == nil && approved {
				state.mutex.Lock()
				state.paired = true
				state.pin = ""
				state.mutex.Unlock()
			}
		}
	}
}

func (p *pairer) request(ctx context.Context, method, path string, body any, token string, out any) (int, []byte, error) {
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return 0, nil, err
		}
		reader = bytes.NewReader(data)
	}
	request, err := http.NewRequestWithContext(ctx, method, p.baseURL+path, reader)
	if err != nil {
		return 0, nil, err
	}
	request.SetBasicAuth(p.username, p.password)
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		request.Header.Set("X-CSRF-Token", token)
	}
	response, err := p.client.client.Do(request)
	if err != nil {
		return 0, nil, err
	}
	defer response.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if out != nil && len(data) > 0 {
		_ = json.Unmarshal(data, out)
	}
	return response.StatusCode, data, nil
}

func (p *pairer) csrf(ctx context.Context) string {
	status, data, err := p.request(ctx, http.MethodGet, "/api/csrf-token", nil, "", nil)
	if err != nil || status >= 400 {
		return ""
	}
	var fields map[string]any
	if json.Unmarshal(data, &fields) == nil {
		for _, key := range []string{"token", "csrf_token", "csrfToken"} {
			if value, ok := fields[key].(string); ok && value != "" {
				return value
			}
		}
	}
	return strings.TrimSpace(string(data))
}

func (p *pairer) approve(ctx context.Context, pin string) (bool, error) {
	token := p.csrf(ctx)
	var list struct {
		Pairings []pairingRequest `json:"pairings"`
	}
	status, _, err := p.request(ctx, http.MethodGet, "/api/pin", nil, token, &list)
	if err != nil {
		return false, err
	}
	legacy := status == http.StatusNotFound
	selected := ""
	if !legacy {
		for _, pending := range list.Pairings {
			if p.matches(pending.Address) {
				selected = pending.ID
				break
			}
		}
		if selected == "" && len(list.Pairings) == 1 && p.matches(list.Pairings[0].Address) {
			selected = list.Pairings[0].ID
		}
		if selected == "" {
			return false, nil
		}
	}
	body := map[string]any{
		"pin":  pin,
		"name": p.clientName,
	}
	if selected != "" {
		body["pairing_id"] = selected
	}
	var result struct {
		Status bool `json:"status"`
	}
	postStatus, _, err := p.request(ctx, http.MethodPost, "/api/pin", body, token, &result)
	if err != nil {
		return false, err
	}
	if postStatus >= 400 {
		return false, fmt.Errorf("sunshine pairing rejected with status %d", postStatus)
	}
	return result.Status, nil
}

func (p *pairer) matches(address string) bool {
	if p.peer == "" {
		return true
	}
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		host = address
	}
	return strings.Trim(host, "[]") == strings.Trim(p.peer, "[]")
}

var _ = errors.New
