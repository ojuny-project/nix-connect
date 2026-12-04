package pairing

import (
	"bytes"
	"crypto/ecdh"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/hkdf"
)

func startRequest(t *testing.T, manager *Manager) Request {
	t.Helper()
	request, err := manager.Start("peer", "key", "ssh-ed25519 AAAA", "host")
	if err != nil {
		t.Fatal(err)
	}
	return request
}

func recipient(t *testing.T) (*ecdh.PrivateKey, []byte) {
	t.Helper()
	private, public, err := NewEphemeral()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := base64.StdEncoding.DecodeString(public)
	if err != nil {
		t.Fatal(err)
	}
	return private, raw
}

// INVENTORY: pairing.1.1
func TestDefaultTTLIsTwoMinutes(t *testing.T) {
	if manager := New("self"); manager.TTL != 2*time.Minute {
		t.Fatalf("unexpected ttl %v", manager.TTL)
	}
}

// INVENTORY: pairing.1.2
func TestExpiresIsCreatedPlusTTL(t *testing.T) {
	manager := New("self")
	request := startRequest(t, manager)
	if !request.Expires.Equal(request.Created.Add(manager.TTL)) {
		t.Fatalf("Expires %v is not Created %v plus %v", request.Expires, request.Created, manager.TTL)
	}
}

// INVENTORY: pairing.1.3
func TestNonPositiveTTLFallsBackToTwoMinutes(t *testing.T) {
	for _, ttl := range []time.Duration{0, -time.Second} {
		manager := New("self")
		manager.TTL = ttl
		request := startRequest(t, manager)
		if difference := request.Expires.Sub(request.Created); difference != 2*time.Minute {
			t.Fatalf("ttl %v produced %v", ttl, difference)
		}
	}
}

// INVENTORY: pairing.2.1
func TestRequestIDIsSixteenHexCharacters(t *testing.T) {
	request := startRequest(t, New("self"))
	if !regexp.MustCompile(`^[0-9a-f]{16}$`).MatchString(request.ID) {
		t.Fatalf("unexpected id %q", request.ID)
	}
}

// INVENTORY: pairing.2.2
func TestRequestCodeIsSixDigits(t *testing.T) {
	request := startRequest(t, New("self"))
	if !regexp.MustCompile(`^[0-9]{6}$`).MatchString(request.Code) {
		t.Fatalf("unexpected code %q", request.Code)
	}
}

// INVENTORY: pairing.2.3
func TestRequestRecordsEveryField(t *testing.T) {
	manager := New("self")
	request, err := manager.Start("peer", "key", "ssh-ed25519 AAAA", "host")
	if err != nil {
		t.Fatal(err)
	}
	if request.PeerID != "peer" || request.PeerKey != "key" || request.ManagerKey != "ssh-ed25519 AAAA" || request.Hostname != "host" {
		t.Fatalf("unexpected request %+v", request)
	}
	if request.Created.IsZero() || request.Expires.IsZero() {
		t.Fatalf("timestamps are zero: %+v", request)
	}
}

// INVENTORY: pairing.2.4
func TestRequestIsStoredAndPending(t *testing.T) {
	manager := New("self")
	request := startRequest(t, manager)
	found := false
	for _, pending := range manager.Pending() {
		if pending.ID == request.ID {
			found = true
		}
	}
	if !found {
		t.Fatalf("request %q is not pending", request.ID)
	}
}

// INVENTORY: pairing.2.5
func TestSuccessiveRequestsHaveDifferentIDs(t *testing.T) {
	manager := New("self")
	first := startRequest(t, manager)
	second := startRequest(t, manager)
	if first.ID == second.ID {
		t.Fatal("successive requests reused an id")
	}
}

// INVENTORY: pairing.3.1
func TestCorrectConfirmationReturnsTheRequest(t *testing.T) {
	manager := New("self")
	request := startRequest(t, manager)
	confirmed, err := manager.Confirm(request.ID, request.Code)
	if err != nil {
		t.Fatal(err)
	}
	if confirmed.ID != request.ID {
		t.Fatalf("returned request %q", confirmed.ID)
	}
}

// INVENTORY: pairing.3.4
func TestSecondConfirmationFails(t *testing.T) {
	manager := New("self")
	request := startRequest(t, manager)
	if _, err := manager.Confirm(request.ID, request.Code); err != nil {
		t.Fatal(err)
	}
	_, err := manager.Confirm(request.ID, request.Code)
	want := fmt.Sprintf("pairing: unknown request %q", request.ID)
	if err == nil || err.Error() != want {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: pairing.4.1
func TestUnknownRequestIsRejected(t *testing.T) {
	_, err := New("self").Confirm("missing", "123456")
	if err == nil || err.Error() != `pairing: unknown request "missing"` {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: pairing.4.2
func TestEmptyRequestIDIsRejected(t *testing.T) {
	_, err := New("self").Confirm("", "")
	if err == nil || err.Error() != `pairing: unknown request ""` {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: pairing.4.3
func TestUnknownConfirmLeavesPending(t *testing.T) {
	manager := New("self")
	startRequest(t, manager)
	_, _ = manager.Confirm("missing", "123456")
	if len(manager.Pending()) != 1 {
		t.Fatalf("unexpected pending count %d", len(manager.Pending()))
	}
}

// INVENTORY: pairing.5.2
func TestExpiredRequestIsDeleted(t *testing.T) {
	manager := New("self")
	manager.TTL = 10 * time.Millisecond
	request := startRequest(t, manager)
	time.Sleep(20 * time.Millisecond)
	if _, err := manager.Confirm(request.ID, request.Code); !errors.Is(err, ErrExpired) {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, err := manager.Confirm(request.ID, request.Code); err == nil || !strings.Contains(err.Error(), "unknown request") {
		t.Fatalf("expired request was kept: %v", err)
	}
}

// INVENTORY: pairing.5.3
func TestPendingHidesExpiredWithoutDeleting(t *testing.T) {
	manager := New("self")
	manager.TTL = 10 * time.Millisecond
	request := startRequest(t, manager)
	time.Sleep(20 * time.Millisecond)
	if len(manager.Pending()) != 0 {
		t.Fatal("expired request is still pending")
	}
	if _, err := manager.Confirm(request.ID, request.Code); !errors.Is(err, ErrExpired) {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: pairing.5.4
func TestRequestBeforeExpiryIsAccepted(t *testing.T) {
	manager := New("self")
	manager.TTL = time.Second
	request := startRequest(t, manager)
	if _, err := manager.Confirm(request.ID, request.Code); err != nil {
		t.Fatalf("live request was rejected: %v", err)
	}
}

// INVENTORY: pairing.6.1
func TestWrongCodeReturnsMismatch(t *testing.T) {
	manager := New("self")
	request := startRequest(t, manager)
	_, err := manager.Confirm(request.ID, "000000")
	if err == nil || err.Error() != "pairing: code mismatch" {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: pairing.6.3
func TestEmptyCodeIsRejected(t *testing.T) {
	manager := New("self")
	request := startRequest(t, manager)
	_, err := manager.Confirm(request.ID, "")
	if err == nil || err.Error() != "pairing: code mismatch" {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: pairing.6.4
func TestCodeWithWhitespaceIsRejected(t *testing.T) {
	manager := New("self")
	request := startRequest(t, manager)
	_, err := manager.Confirm(request.ID, " "+request.Code)
	if err == nil || err.Error() != "pairing: code mismatch" {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: pairing.7.2
func TestCodeIsZeroPadded(t *testing.T) {
	for index := 0; index < 1000; index++ {
		code := Code("a", fmt.Sprintf("peer-%d", index))
		if strings.HasPrefix(code, "0") {
			if len(code) != 6 {
				t.Fatalf("unexpected padded code %q", code)
			}
			return
		}
	}
	t.Skip("no code below 100000 was found")
}

// INVENTORY: pairing.7.4
func TestCodeDependsOnBothIdentities(t *testing.T) {
	if Code("self", "keyA") == Code("self", "keyB") {
		t.Fatal("different keys produced the same code")
	}
}

func sealed(t *testing.T, plaintext, code string) (Envelope, *ecdh.PrivateKey) {
	t.Helper()
	private, public := recipient(t)
	envelope, err := Seal(public, []byte(plaintext), code)
	if err != nil {
		t.Fatal(err)
	}
	return envelope, private
}

// INVENTORY: pairing.8.1
func TestEnvelopeCarriesEveryField(t *testing.T) {
	envelope, _ := sealed(t, "secret", "123456")
	if envelope.Version == 0 || envelope.Ephemeral == "" || envelope.Nonce == "" || envelope.Ciphertext == "" {
		t.Fatalf("unexpected envelope %+v", envelope)
	}
}

// INVENTORY: pairing.8.2
func TestEnvelopeVersionIsOne(t *testing.T) {
	envelope, _ := sealed(t, "secret", "123456")
	if envelope.Version != 1 {
		t.Fatalf("unexpected version %d", envelope.Version)
	}
}

// INVENTORY: pairing.8.3
func TestEnvelopeFieldsAreStandardBase64(t *testing.T) {
	envelope, _ := sealed(t, "secret", "123456")
	for name, value := range map[string]string{
		"ephemeral":  envelope.Ephemeral,
		"nonce":      envelope.Nonce,
		"ciphertext": envelope.Ciphertext,
	} {
		if _, err := base64.StdEncoding.DecodeString(value); err != nil {
			t.Fatalf("%s is not standard base64: %v", name, err)
		}
	}
}

// INVENTORY: pairing.8.4
func TestEnvelopeJSONRoundTrip(t *testing.T) {
	envelope, _ := sealed(t, "secret", "123456")
	data, err := json.Marshal(envelope)
	if err != nil {
		t.Fatal(err)
	}
	var decoded Envelope
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded != envelope {
		t.Fatalf("round trip changed the envelope: %+v", decoded)
	}
}

// INVENTORY: pairing.9.2
func TestWrongRecipientCannotOpen(t *testing.T) {
	envelope, _ := sealed(t, "secret", "123456")
	wrong, _ := recipient(t)
	if _, err := Open(wrong, envelope, "123456"); err == nil {
		t.Fatal("wrong recipient opened the envelope")
	}
}

func tamper(t *testing.T, value string) string {
	t.Helper()
	raw, err := base64.StdEncoding.DecodeString(value)
	if err != nil {
		t.Fatal(err)
	}
	raw[0] ^= 0xff
	return base64.StdEncoding.EncodeToString(raw)
}

// INVENTORY: pairing.9.4
func TestTamperedCiphertextFails(t *testing.T) {
	envelope, private := sealed(t, "secret", "123456")
	envelope.Ciphertext = tamper(t, envelope.Ciphertext)
	if _, err := Open(private, envelope, "123456"); err == nil {
		t.Fatal("tampered ciphertext was accepted")
	}
}

// INVENTORY: pairing.9.5
func TestTamperedNonceFails(t *testing.T) {
	envelope, private := sealed(t, "secret", "123456")
	envelope.Nonce = tamper(t, envelope.Nonce)
	if _, err := Open(private, envelope, "123456"); err == nil {
		t.Fatal("tampered nonce was accepted")
	}
}

// INVENTORY: pairing.9.6
func TestSealUsesFreshEphemeralAndNonce(t *testing.T) {
	_, public := recipient(t)
	first, err := Seal(public, []byte("secret"), "123456")
	if err != nil {
		t.Fatal(err)
	}
	second, err := Seal(public, []byte("secret"), "123456")
	if err != nil {
		t.Fatal(err)
	}
	if first.Ephemeral == second.Ephemeral || first.Nonce == second.Nonce {
		t.Fatal("seal reused an ephemeral key or nonce")
	}
}

// INVENTORY: pairing.10.1
func TestOpenRejectsUnsupportedVersionText(t *testing.T) {
	envelope, private := sealed(t, "secret", "123456")
	envelope.Version = 2
	_, err := Open(private, envelope, "123456")
	if err == nil || err.Error() != "pairing: unsupported envelope version" {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: pairing.10.2
func TestOpenRejectsBadEphemeralBase64(t *testing.T) {
	envelope, private := sealed(t, "secret", "123456")
	envelope.Ephemeral = "%%%"
	if _, err := Open(private, envelope, "123456"); err == nil {
		t.Fatal("invalid ephemeral was accepted")
	}
}

// INVENTORY: pairing.10.3
func TestOpenRejectsWrongEphemeralSize(t *testing.T) {
	envelope, private := sealed(t, "secret", "123456")
	envelope.Ephemeral = base64.StdEncoding.EncodeToString(make([]byte, 16))
	if _, err := Open(private, envelope, "123456"); err == nil {
		t.Fatal("short ephemeral was accepted")
	}
}

// INVENTORY: pairing.10.4
func TestOpenRejectsBadNonceOrCiphertextBase64(t *testing.T) {
	envelope, private := sealed(t, "secret", "123456")
	badNonce := envelope
	badNonce.Nonce = "%%%"
	if _, err := Open(private, badNonce, "123456"); err == nil {
		t.Fatal("invalid nonce was accepted")
	}
	badCiphertext := envelope
	badCiphertext.Ciphertext = "%%%"
	if _, err := Open(private, badCiphertext, "123456"); err == nil {
		t.Fatal("invalid ciphertext was accepted")
	}
}

// INVENTORY: pairing.11.1
func TestDeriveKeyIsStable(t *testing.T) {
	secret := bytes.Repeat([]byte{0x01}, 32)
	first, err := deriveKey(secret, "123456")
	if err != nil {
		t.Fatal(err)
	}
	second, err := deriveKey(secret, "123456")
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != 32 || !bytes.Equal(first, second) {
		t.Fatal("derived keys differ")
	}
}

// INVENTORY: pairing.11.2
func TestDifferentCodesDeriveDifferentKeys(t *testing.T) {
	secret := bytes.Repeat([]byte{0x02}, 32)
	first, _ := deriveKey(secret, "111111")
	second, _ := deriveKey(secret, "222222")
	if bytes.Equal(first, second) {
		t.Fatal("different codes produced the same key")
	}
}

// INVENTORY: pairing.11.3
func TestDifferentSecretsDeriveDifferentKeys(t *testing.T) {
	first, _ := deriveKey(bytes.Repeat([]byte{0x03}, 32), "123456")
	second, _ := deriveKey(bytes.Repeat([]byte{0x04}, 32), "123456")
	if bytes.Equal(first, second) {
		t.Fatal("different secrets produced the same key")
	}
}

// INVENTORY: pairing.11.4
func TestDeriveKeyUsesTheFixedInfoString(t *testing.T) {
	secret := bytes.Repeat([]byte{0x05}, 32)
	derived, err := deriveKey(secret, "123456")
	if err != nil {
		t.Fatal(err)
	}
	reader := hkdf.New(sha256.New, secret, []byte("123456"), []byte("nix-connect-key-share"))
	expected := make([]byte, 32)
	if _, err := io.ReadFull(reader, expected); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(derived, expected) {
		t.Fatal("derivation uses a different info string")
	}
}

// INVENTORY: pairing.12.1
func TestNewEphemeralReturnsAKeyAndText(t *testing.T) {
	private, text, err := NewEphemeral()
	if err != nil {
		t.Fatal(err)
	}
	if private == nil || text == "" {
		t.Fatalf("unexpected result %v %q", private, text)
	}
	if _, err := base64.StdEncoding.DecodeString(text); err != nil {
		t.Fatal(err)
	}
}

// INVENTORY: pairing.12.2
func TestEphemeralPublicTextIsThirtyTwoBytes(t *testing.T) {
	_, text, err := NewEphemeral()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := base64.StdEncoding.DecodeString(text)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) != 32 {
		t.Fatalf("unexpected length %d", len(raw))
	}
}

// INVENTORY: pairing.12.3
func TestEphemeralKeysAreFresh(t *testing.T) {
	_, first, _ := NewEphemeral()
	_, second, _ := NewEphemeral()
	if first == second {
		t.Fatal("ephemeral keys were reused")
	}
}

// INVENTORY: pairing.12.4
func TestEphemeralKeyCompletesECDH(t *testing.T) {
	private, text, err := NewEphemeral()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := base64.StdEncoding.DecodeString(text)
	if err != nil {
		t.Fatal(err)
	}
	public, err := ecdh.X25519().NewPublicKey(raw)
	if err != nil {
		t.Fatal(err)
	}
	shared, err := private.ECDH(public)
	if err != nil {
		t.Fatal(err)
	}
	if len(shared) != 32 {
		t.Fatalf("unexpected shared secret length %d", len(shared))
	}
}

func alternateCode(code string) string {
	last := code[len(code)-1]
	if last == '0' {
		return code[:len(code)-1] + "1"
	}
	return code[:len(code)-1] + "0"
}

// INVENTORY: pairing.13.1
func TestOneCharacterDifferenceIsRejected(t *testing.T) {
	manager := New("self")
	request := startRequest(t, manager)
	_, err := manager.Confirm(request.ID, alternateCode(request.Code))
	if err == nil || err.Error() != "pairing: code mismatch" {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: pairing.13.2
func TestDifferentLengthCodesAreRejected(t *testing.T) {
	manager := New("self")
	request := startRequest(t, manager)
	for _, code := range []string{"12345", "1234567"} {
		if _, err := manager.Confirm(request.ID, code); err == nil {
			t.Fatalf("code %q was accepted", code)
		}
	}
}

// INVENTORY: pairing.13.3
func TestCodeComparisonIsConstantTime(t *testing.T) {
	data, err := os.ReadFile("pairing.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "subtle.ConstantTimeCompare") {
		t.Fatal("the code comparison is not constant time")
	}
}

// INVENTORY: pairing.13.4
func TestIdenticalCodeIsAccepted(t *testing.T) {
	manager := New("self")
	request := startRequest(t, manager)
	if _, err := manager.Confirm(request.ID, request.Code); err != nil {
		t.Fatal(err)
	}
}

// INVENTORY: pairing.14.1
func TestPendingReturnsOnlyLiveRequests(t *testing.T) {
	manager := New("self")
	manager.TTL = 10 * time.Millisecond
	expired := startRequest(t, manager)
	time.Sleep(20 * time.Millisecond)
	manager.TTL = time.Hour
	live := startRequest(t, manager)
	pending := manager.Pending()
	if len(pending) != 1 || pending[0].ID != live.ID {
		t.Fatalf("unexpected pending %+v (expired %q)", pending, expired.ID)
	}
}

// INVENTORY: pairing.14.2
func TestPendingSortsByCreationTime(t *testing.T) {
	manager := New("self")
	first := startRequest(t, manager)
	time.Sleep(2 * time.Millisecond)
	second := startRequest(t, manager)
	pending := manager.Pending()
	if len(pending) != 2 || pending[0].ID != first.ID || pending[1].ID != second.ID {
		t.Fatalf("unexpected order: %+v", pending)
	}
}

// INVENTORY: pairing.14.3
func TestPendingOnEmptyManagerIsNonNil(t *testing.T) {
	pending := New("self").Pending()
	if pending == nil || len(pending) != 0 {
		t.Fatalf("unexpected pending %#v", pending)
	}
}
