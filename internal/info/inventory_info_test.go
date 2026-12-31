package info

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"strings"
	"testing"
	"time"

	"github.com/ojuny-project/nix-connect/internal/identity"
)

func keyPair(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return public, private
}

func fullPayload(public ed25519.PublicKey) Payload {
	return Payload{
		ID:            identity.Fingerprint(public),
		Version:       Version,
		Hostname:      "target",
		Model:         "model",
		Account:       "nixos",
		Kind:          "installed",
		Addresses:     []string{"10.0.0.1", "10.0.0.2"},
		SSHPort:       22,
		ControlPort:   5061,
		WebGUI:        true,
		WebGUIPort:    8787,
		Registered:    true,
		ServerWeb:     true,
		ServerWebPort: 8790,
		Capabilities:  []string{"ssh", "deploy"},
		Job:           "installing",
		Daemon:        "0.1.0",
		Timestamp:     1700000000,
		PublicKey:     public,
	}
}

func encode(t *testing.T, payload Payload, private ed25519.PrivateKey) []byte {
	t.Helper()
	data, err := payload.Encode(private)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func resign(t *testing.T, data []byte, private ed25519.PrivateKey) []byte {
	t.Helper()
	index := bytes.LastIndex(data, []byte("\nsig="))
	if index < 0 {
		t.Fatal("no signature marker")
	}
	signed := data[:index]
	signature := ed25519.Sign(private, signed)
	return append(append(append([]byte{}, signed...), []byte("\nsig=")...), []byte(base64.StdEncoding.EncodeToString(signature))...)
}

func replaceSigned(t *testing.T, data []byte, old, replacement string, private ed25519.PrivateKey) []byte {
	t.Helper()
	index := bytes.LastIndex(data, []byte("\nsig="))
	signed := data[:index]
	if !bytes.Contains(signed, []byte(old)) {
		t.Fatalf("signed block does not contain %q", old)
	}
	updated := bytes.Replace(signed, []byte(old), []byte(replacement), 1)
	signature := ed25519.Sign(private, updated)
	return append(append(append([]byte{}, updated...), []byte("\nsig=")...), []byte(base64.StdEncoding.EncodeToString(signature))...)
}

func replaceRaw(data []byte, old, replacement string) []byte {
	return bytes.Replace(data, []byte(old), []byte(replacement), 1)
}

// INVENTORY: info.1.1
func TestEncodedFieldOrder(t *testing.T) {
	public, private := keyPair(t)
	data := encode(t, fullPayload(public), private)
	lines := strings.Split(string(data), "\n")
	expected := []string{
		"id=", "version=", "hostname=", "model=", "account=", "kind=", "addresses=",
		"ssh-port=", "control-port=", "web-gui=", "web-gui-port=", "registered=",
		"server-web=", "server-web-port=", "capabilities=", "job=", "daemon=", "timestamp=", "key=", "sig=",
	}
	if len(lines) != len(expected) {
		t.Fatalf("unexpected line count %d: %q", len(lines), lines)
	}
	for index, prefix := range expected {
		if !strings.HasPrefix(lines[index], prefix) {
			t.Fatalf("line %d is %q, want prefix %q", index, lines[index], prefix)
		}
	}
}

// INVENTORY: info.1.2
func TestCommaJoinedLists(t *testing.T) {
	public, private := keyPair(t)
	data := encode(t, fullPayload(public), private)
	text := string(data)
	if !strings.Contains(text, "addresses=10.0.0.1,10.0.0.2") {
		t.Fatalf("addresses were not comma joined: %q", text)
	}
	if !strings.Contains(text, "capabilities=ssh,deploy") {
		t.Fatalf("capabilities were not comma joined: %q", text)
	}
}

// INVENTORY: info.1.3
func TestPayloadFieldsRoundTrip(t *testing.T) {
	public, private := keyPair(t)
	original := fullPayload(public)
	decoded, err := Decode(encode(t, original, private))
	if err != nil {
		t.Fatal(err)
	}
	if decoded.ID != original.ID || decoded.Hostname != original.Hostname || decoded.Registered != original.Registered {
		t.Fatalf("identity fields changed: %+v", decoded)
	}
	if decoded.SSHPort != original.SSHPort || len(decoded.Addresses) != len(original.Addresses) {
		t.Fatalf("connection fields changed: %+v", decoded)
	}
	if !decoded.WebGUI || decoded.WebGUIPort != 8787 {
		t.Fatalf("web GUI fields changed: %+v", decoded)
	}
	if !decoded.ServerWeb || decoded.ServerWebPort != 8790 {
		t.Fatalf("server web fields changed: %+v", decoded)
	}
}

func TestMissingWebGUIFieldsDefaultToDisabled(t *testing.T) {
	public, private := keyPair(t)
	data := encode(t, fullPayload(public), private)
	data = replaceSigned(t, data, "web-gui=1\n", "", private)
	data = replaceSigned(t, data, "web-gui-port=8787\n", "", private)
	decoded, err := Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	if decoded.WebGUI || decoded.WebGUIPort != 0 {
		t.Fatalf("missing web GUI fields were decoded as enabled: %+v", decoded)
	}
}

// INVENTORY: info.1.4
func TestEmptyAddressesRoundTripToNil(t *testing.T) {
	public, private := keyPair(t)
	payload := fullPayload(public)
	payload.Addresses = nil
	data := encode(t, payload, private)
	if !strings.Contains(string(data), "\naddresses=\n") {
		t.Fatalf("empty addresses were not encoded as an empty value: %q", data)
	}
	decoded, err := Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	if decoded.Addresses != nil {
		t.Fatalf("empty addresses decoded as %#v", decoded.Addresses)
	}
}

// INVENTORY: info.1.5
func TestHostnameWithPunctuationRoundTrips(t *testing.T) {
	public, private := keyPair(t)
	payload := fullPayload(public)
	payload.Hostname = "host:1/ops"
	decoded, err := Decode(encode(t, payload, private))
	if err != nil {
		t.Fatal(err)
	}
	if decoded.Hostname != "host:1/ops" {
		t.Fatalf("hostname changed to %q", decoded.Hostname)
	}
}

// INVENTORY: info.2.1
func TestSchemaVersionConstant(t *testing.T) {
	if Version != "1" {
		t.Fatalf("unexpected version %q", Version)
	}
}

// INVENTORY: info.2.2
func TestEmptyVersionEncodesAsSchemaVersion(t *testing.T) {
	public, private := keyPair(t)
	payload := fullPayload(public)
	payload.Version = ""
	if !strings.Contains(string(encode(t, payload, private)), "\nversion=1\n") {
		t.Fatal("empty version did not encode as 1")
	}
}

// INVENTORY: info.2.3
func TestDaemonVersionIsSeparate(t *testing.T) {
	public, private := keyPair(t)
	payload := fullPayload(public)
	payload.Version = ""
	payload.Daemon = "0.1.0"
	text := string(encode(t, payload, private))
	if !strings.Contains(text, "\nversion=1\n") || !strings.Contains(text, "\ndaemon=0.1.0\n") {
		t.Fatalf("unexpected version and daemon fields: %q", text)
	}
}

// INVENTORY: info.3.1
func TestSignedBlockIsKeyValueLines(t *testing.T) {
	public, private := keyPair(t)
	data := encode(t, fullPayload(public), private)
	index := bytes.LastIndex(data, []byte("\nsig="))
	for _, line := range strings.Split(string(data[:index]), "\n") {
		if !strings.Contains(line, "=") {
			t.Fatalf("line is not key=value: %q", line)
		}
	}
	if strings.Contains(string(data[:index]), "{") {
		t.Fatal("signed block looks like JSON")
	}
}

// INVENTORY: info.3.2
func TestSignatureIsTheFinalLine(t *testing.T) {
	public, private := keyPair(t)
	lines := strings.Split(string(encode(t, fullPayload(public), private)), "\n")
	last := lines[len(lines)-1]
	if !strings.HasPrefix(last, "sig=") {
		t.Fatalf("last line is %q", last)
	}
	if _, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(last, "sig=")); err != nil {
		t.Fatalf("signature is not base64: %v", err)
	}
}

// INVENTORY: info.3.3
func TestKeyLineIsRawBase64(t *testing.T) {
	public, private := keyPair(t)
	text := string(encode(t, fullPayload(public), private))
	var value string
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, "key=") {
			value = strings.TrimPrefix(line, "key=")
		}
	}
	raw, err := base64.StdEncoding.DecodeString(value)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(raw, public) {
		t.Fatal("key line does not hold the raw public key")
	}
}

// INVENTORY: info.3.5
func TestValueContainingEqualsIsPreserved(t *testing.T) {
	public, private := keyPair(t)
	payload := fullPayload(public)
	payload.Job = "a=b"
	data := encode(t, payload, private)
	if !strings.Contains(string(data), "\njob=a=b\n") {
		t.Fatalf("value was truncated: %q", data)
	}
	decoded, err := Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	if decoded.Job != "a=b" {
		t.Fatalf("decoded job %q", decoded.Job)
	}
}

// INVENTORY: info.4.1
func TestEmptyVersionIsFilledBeforeSigning(t *testing.T) {
	public, private := keyPair(t)
	payload := fullPayload(public)
	payload.Version = ""
	data := encode(t, payload, private)
	if !strings.Contains(string(data), "version=1") {
		t.Fatalf("version was not defaulted: %q", data)
	}
	if _, err := Decode(data); err != nil {
		t.Fatal(err)
	}
}

// INVENTORY: info.4.2
func TestZeroTimestampIsFilled(t *testing.T) {
	public, private := keyPair(t)
	payload := fullPayload(public)
	payload.Timestamp = 0
	before := time.Now().Unix()
	decoded, err := Decode(encode(t, payload, private))
	if err != nil {
		t.Fatal(err)
	}
	if decoded.Timestamp < before-1 || decoded.Timestamp > before+1 {
		t.Fatalf("unexpected timestamp %d", decoded.Timestamp)
	}
}

// INVENTORY: info.4.3
func TestExplicitVersionAndTimestampAreKept(t *testing.T) {
	public, private := keyPair(t)
	payload := fullPayload(public)
	payload.Version = "1"
	payload.Timestamp = 1700000000
	decoded, err := Decode(encode(t, payload, private))
	if err != nil {
		t.Fatal(err)
	}
	if decoded.Version != "1" || decoded.Timestamp != 1700000000 {
		t.Fatalf("fields were overwritten: %+v", decoded)
	}
}

// INVENTORY: info.4.4
func TestDefaultTimestampMatchesEncodeTime(t *testing.T) {
	public, private := keyPair(t)
	payload := fullPayload(public)
	payload.Timestamp = 0
	encoded := time.Now().Unix()
	decoded, err := Decode(encode(t, payload, private))
	if err != nil {
		t.Fatal(err)
	}
	if difference := decoded.Timestamp - encoded; difference < -1 || difference > 1 {
		t.Fatalf("timestamp differs by %d seconds", difference)
	}
}

// INVENTORY: info.5.1
func TestSignatureCoversTheWholeSignedBlock(t *testing.T) {
	public, private := keyPair(t)
	data := encode(t, fullPayload(public), private)
	index := bytes.LastIndex(data, []byte("\nsig="))
	signature, err := base64.StdEncoding.DecodeString(string(data[index+len("\nsig="):]))
	if err != nil {
		t.Fatal(err)
	}
	if !ed25519.Verify(public, data[:index], signature) {
		t.Fatal("signature does not cover the signed block")
	}
}

// INVENTORY: info.5.2
func TestDecodeUsesTheLastSignatureMarker(t *testing.T) {
	public, private := keyPair(t)
	payload := fullPayload(public)
	payload.Job = "first\nsig=embedded"
	if _, err := Decode(encode(t, payload, private)); err != nil {
		t.Fatalf("embedded marker broke decode: %v", err)
	}
}

// INVENTORY: info.5.3
func TestTrailingBytesAfterTheSignatureFail(t *testing.T) {
	public, private := keyPair(t)
	data := append(encode(t, fullPayload(public), private), 'x')
	_, err := Decode(data)
	if err == nil {
		t.Fatal("trailing bytes were accepted")
	}
	if err.Error() != "info: invalid signature encoding" && err.Error() != "info: signature verification failed" {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: info.5.4
func TestEmbeddedSignatureMarkerDoesNotShortenTheRange(t *testing.T) {
	public, private := keyPair(t)
	payload := fullPayload(public)
	payload.Job = "sig=abc"
	data := encode(t, payload, private)
	index := bytes.LastIndex(data, []byte("\nsig="))
	signature, err := base64.StdEncoding.DecodeString(string(data[index+len("\nsig="):]))
	if err != nil {
		t.Fatal(err)
	}
	if !ed25519.Verify(public, data[:index], signature) {
		t.Fatal("the signed range was shortened")
	}
}

// INVENTORY: info.6.1
// INVENTORY: info.16.3
func TestShortPrivateKeyIsRejected(t *testing.T) {
	public, _ := keyPair(t)
	payload := fullPayload(public)
	if _, err := payload.Encode(ed25519.PrivateKey(make([]byte, 32))); err == nil || err.Error() != "info: invalid signing key" {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: info.6.2
func TestNilPrivateKeyIsRejected(t *testing.T) {
	public, _ := keyPair(t)
	payload := fullPayload(public)
	if _, err := payload.Encode(nil); err == nil || err.Error() != "info: invalid signing key" {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: info.6.3
func TestInvalidSigningKeyProducesNoPayload(t *testing.T) {
	public, _ := keyPair(t)
	payload := fullPayload(public)
	for _, private := range []ed25519.PrivateKey{nil, make([]byte, 32)} {
		data, err := payload.Encode(private)
		if err == nil || data != nil {
			t.Fatalf("unexpected output %q with error %v", data, err)
		}
	}
}

// INVENTORY: info.7.1
func TestWrongSizedPublicKeyIsRejected(t *testing.T) {
	_, private := keyPair(t)
	for _, public := range []ed25519.PublicKey{nil, make([]byte, 16)} {
		payload := fullPayload(public)
		if _, err := payload.Encode(private); err == nil || err.Error() != "info: missing public key" {
			t.Fatalf("unexpected error: %v", err)
		}
	}
}

// INVENTORY: info.7.2
func TestNilPublicKeyIsRejected(t *testing.T) {
	_, private := keyPair(t)
	payload := fullPayload(nil)
	if _, err := payload.Encode(private); err == nil || err.Error() != "info: missing public key" {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: info.7.3
func TestValidKeyPairProducesASignature(t *testing.T) {
	public, private := keyPair(t)
	data := encode(t, fullPayload(public), private)
	if !strings.Contains(string(data), "\nsig=") {
		t.Fatalf("no signature line: %q", data)
	}
}

// INVENTORY: info.8.1
func TestPayloadWithoutSignatureIsRejected(t *testing.T) {
	if _, err := Decode([]byte("id=x\nhostname=h")); err == nil || err.Error() != "info: missing signature" {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: info.8.2
func TestEmptyInputIsRejected(t *testing.T) {
	if _, err := Decode(nil); err == nil || err.Error() != "info: missing signature" {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: info.8.3
func TestUnsignedFieldTextIsRejected(t *testing.T) {
	if _, err := Decode([]byte("id=x\nversion=1\nhostname=h\nkey=abc")); err == nil || err.Error() != "info: missing signature" {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: info.9.1
func TestInvalidPublicKeyBase64IsRejected(t *testing.T) {
	public, private := keyPair(t)
	data := encode(t, fullPayload(public), private)
	text := string(replaceRaw(data, "key="+base64.StdEncoding.EncodeToString(public), "key=not-base64"))
	_, err := Decode([]byte(text))
	if err == nil || err.Error() != "info: invalid public key" {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: info.9.2
func TestWrongSizedPublicKeyIsRejectedOnDecode(t *testing.T) {
	public, private := keyPair(t)
	data := encode(t, fullPayload(public), private)
	short := base64.StdEncoding.EncodeToString(make([]byte, 16))
	text := string(replaceRaw(data, "key="+base64.StdEncoding.EncodeToString(public), "key="+short))
	_, err := Decode([]byte(text))
	if err == nil || err.Error() != "info: invalid public key" {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: info.9.3
func TestMissingKeyLineIsRejected(t *testing.T) {
	public, private := keyPair(t)
	data := encode(t, fullPayload(public), private)
	text := strings.Replace(string(data), "key="+base64.StdEncoding.EncodeToString(public)+"\n", "", 1)
	_, err := Decode([]byte(text))
	if err == nil || err.Error() != "info: invalid public key" {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: info.9.4
func TestBadKeyIsReportedBeforeTheSignature(t *testing.T) {
	public, private := keyPair(t)
	data := encode(t, fullPayload(public), private)
	data = replaceRaw(data, "key="+base64.StdEncoding.EncodeToString(public), "key=not-base64")
	data = replaceRaw(data, "sig=", "sig=%%%")
	_, err := Decode(data)
	if err == nil || err.Error() != "info: invalid public key" {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: info.10.1
func TestInvalidSignatureBase64IsRejected(t *testing.T) {
	public, private := keyPair(t)
	data := encode(t, fullPayload(public), private)
	index := bytes.LastIndex(data, []byte("\nsig="))
	text := string(data[:index]) + "\nsig=%%%"
	_, err := Decode([]byte(text))
	if err == nil || err.Error() != "info: invalid signature encoding" {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: info.10.2
func TestWrongSizedSignatureIsRejected(t *testing.T) {
	public, private := keyPair(t)
	data := encode(t, fullPayload(public), private)
	index := bytes.LastIndex(data, []byte("\nsig="))
	short := base64.StdEncoding.EncodeToString(make([]byte, 10))
	text := string(data[:index]) + "\nsig=" + short
	_, err := Decode([]byte(text))
	if err == nil || err.Error() != "info: invalid signature encoding" {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: info.10.3
func TestTruncatedSignatureIsRejected(t *testing.T) {
	public, private := keyPair(t)
	data := encode(t, fullPayload(public), private)
	truncated := data[:len(data)-10]
	_, err := Decode(truncated)
	if err == nil {
		t.Fatal("truncated signature was accepted")
	}
}

// INVENTORY: info.10.4
func TestTrailingWhitespaceAfterTheSignatureIsTolerated(t *testing.T) {
	public, private := keyPair(t)
	data := append(encode(t, fullPayload(public), private), []byte("\n  ")...)
	if _, err := Decode(data); err != nil {
		t.Fatalf("whitespace broke decode: %v", err)
	}
}

// INVENTORY: info.11.1
func TestWrongSignerIsRejected(t *testing.T) {
	firstPublic, _ := keyPair(t)
	_, secondPrivate := keyPair(t)
	data := encode(t, fullPayload(firstPublic), secondPrivate)
	_, err := Decode(data)
	if err == nil || err.Error() != "info: signature verification failed" {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: info.11.2
func TestEditedHostnameFailsVerification(t *testing.T) {
	public, private := keyPair(t)
	data := encode(t, fullPayload(public), private)
	edited := replaceRaw(data, "hostname=target", "hostname=evil")
	_, err := Decode(edited)
	if err == nil || err.Error() != "info: signature verification failed" {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: info.11.3
func TestEditedRegisteredFlagFailsVerification(t *testing.T) {
	public, private := keyPair(t)
	payload := fullPayload(public)
	payload.Registered = false
	data := encode(t, payload, private)
	edited := replaceRaw(data, "registered=0", "registered=1")
	_, err := Decode(edited)
	if err == nil || err.Error() != "info: signature verification failed" {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: info.11.4
func TestSwappedPublicKeyFailsVerification(t *testing.T) {
	public, private := keyPair(t)
	otherPublic, _ := keyPair(t)
	data := encode(t, fullPayload(public), private)
	edited := replaceRaw(data, "key="+base64.StdEncoding.EncodeToString(public), "key="+base64.StdEncoding.EncodeToString(otherPublic))
	_, err := Decode(edited)
	if err == nil || err.Error() != "info: signature verification failed" {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: info.12.1
func TestEmptyIDIsDerivedFromTheKey(t *testing.T) {
	public, private := keyPair(t)
	payload := fullPayload(public)
	payload.ID = ""
	decoded, err := Decode(encode(t, payload, private))
	if err != nil {
		t.Fatal(err)
	}
	if decoded.ID != identity.Fingerprint(public) {
		t.Fatalf("derived id %q", decoded.ID)
	}
}

// INVENTORY: info.12.2
func TestDerivedIDUsesTheIdentityEncoding(t *testing.T) {
	public, private := keyPair(t)
	payload := fullPayload(public)
	payload.ID = ""
	decoded, err := Decode(encode(t, payload, private))
	if err != nil {
		t.Fatal(err)
	}
	if decoded.ID != identity.Fingerprint(decoded.PublicKey) {
		t.Fatal("derived id does not use identity.Fingerprint")
	}
	if strings.Contains(decoded.ID, "=") || decoded.ID != strings.ToUpper(decoded.ID) {
		t.Fatalf("unexpected id encoding %q", decoded.ID)
	}
}

// INVENTORY: info.13.1
func TestMismatchedIDIsRejected(t *testing.T) {
	public, private := keyPair(t)
	payload := fullPayload(public)
	payload.ID = "wrong"
	_, err := Decode(encode(t, payload, private))
	if err == nil || err.Error() != "info: identity does not match key" {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: info.13.2
func TestShortIDIsRejected(t *testing.T) {
	public, private := keyPair(t)
	payload := fullPayload(public)
	payload.ID = identity.Fingerprint(public)[:8]
	_, err := Decode(encode(t, payload, private))
	if err == nil || err.Error() != "info: identity does not match key" {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: info.13.3
func TestPayloadCannotClaimAnotherID(t *testing.T) {
	public, private := keyPair(t)
	otherPublic, _ := keyPair(t)
	payload := fullPayload(public)
	payload.ID = identity.Fingerprint(otherPublic)
	_, err := Decode(encode(t, payload, private))
	if err == nil || err.Error() != "info: identity does not match key" {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: info.14.1
func TestUnsupportedVersionTwoIsRejected(t *testing.T) {
	public, private := keyPair(t)
	payload := fullPayload(public)
	payload.Version = "2"
	_, err := Decode(encode(t, payload, private))
	if err == nil || err.Error() != `info: unsupported version "2"` {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: info.14.2
func TestEmptyVersionIsRejectedOnDecode(t *testing.T) {
	public, private := keyPair(t)
	data := replaceSigned(t, encode(t, fullPayload(public), private), "version=1", "version=", private)
	_, err := Decode(data)
	if err == nil || err.Error() != `info: unsupported version ""` {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: info.14.3
func TestMissingVersionLineIsRejected(t *testing.T) {
	public, private := keyPair(t)
	data := replaceSigned(t, encode(t, fullPayload(public), private), "version=1\n", "", private)
	_, err := Decode(data)
	if err == nil || !strings.Contains(err.Error(), "unsupported version") {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: info.14.4
func TestVersionErrorQuotesTheValue(t *testing.T) {
	public, private := keyPair(t)
	data := replaceSigned(t, encode(t, fullPayload(public), private), "version=1", "version=9", private)
	_, err := Decode(data)
	if err == nil || !strings.Contains(err.Error(), `"9"`) {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: info.15.1
func TestRegisteredBooleanEncoding(t *testing.T) {
	public, private := keyPair(t)
	payload := fullPayload(public)
	payload.Registered = true
	if !strings.Contains(string(encode(t, payload, private)), "\nregistered=1\n") {
		t.Fatal("true was not encoded as 1")
	}
	payload.Registered = false
	if !strings.Contains(string(encode(t, payload, private)), "\nregistered=0\n") {
		t.Fatal("false was not encoded as 0")
	}
}

// INVENTORY: info.15.2
func TestOnlyOneIsTrue(t *testing.T) {
	public, private := keyPair(t)
	payload := fullPayload(public)
	payload.Registered = false
	data := replaceSigned(t, encode(t, payload, private), "registered=0", "registered=yes", private)
	decoded, err := Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	if decoded.Registered {
		t.Fatal("registered=yes was decoded as true")
	}
}

// INVENTORY: info.15.3
func TestMissingRegisteredLineIsFalse(t *testing.T) {
	public, private := keyPair(t)
	payload := fullPayload(public)
	payload.Registered = true
	data := replaceSigned(t, encode(t, payload, private), "registered=1\n", "", private)
	decoded, err := Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	if decoded.Registered {
		t.Fatal("missing registered line decoded as true")
	}
}
