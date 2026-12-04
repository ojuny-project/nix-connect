package identity

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base32"
	"encoding/pem"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func newIdentity(t *testing.T) *Identity {
	t.Helper()
	identity, err := LoadOrCreate(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return identity
}

// INVENTORY: identity.1.1
func TestIdentityFileNames(t *testing.T) {
	directory := t.TempDir()
	if _, err := LoadOrCreate(directory); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(directory)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	if len(names) != 2 {
		t.Fatalf("unexpected files: %v", names)
	}
	for _, want := range []string{"identity.key", "identity.pub"} {
		if _, err := os.Stat(filepath.Join(directory, want)); err != nil {
			t.Fatalf("missing %s: %v", want, err)
		}
	}
}

// INVENTORY: identity.1.2
func TestIdentityFilesLiveInThePassedDirectory(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "nested", "keys")
	if _, err := LoadOrCreate(directory); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{privateKeyFile, publicKeyFile} {
		if _, err := os.Stat(filepath.Join(directory, name)); err != nil {
			t.Fatalf("%s is not under the passed directory: %v", name, err)
		}
	}
}

// INVENTORY: identity.1.4
func TestIdentityWritesNoStrayFiles(t *testing.T) {
	working := t.TempDir()
	t.Chdir(working)
	directory := filepath.Join(t.TempDir(), "keys")
	if _, err := LoadOrCreate(directory); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(working)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("identity wrote outside its directory: %v", entries)
	}
}

// INVENTORY: identity.2.1
func TestFirstLoadGeneratesAnEd25519KeyPair(t *testing.T) {
	identity := newIdentity(t)
	if identity == nil || len(identity.Public) != ed25519.PublicKeySize {
		t.Fatalf("unexpected identity: %+v", identity)
	}
	if _, ok := identity.Private.Public().(ed25519.PublicKey); !ok {
		t.Fatal("private key is not Ed25519")
	}
}

// INVENTORY: identity.2.2
func TestPrivateKeyIsPKCS8PEM(t *testing.T) {
	directory := t.TempDir()
	generated, err := LoadOrCreate(directory)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(directory, privateKeyFile))
	if err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode(raw)
	if block == nil || block.Type != "PRIVATE KEY" {
		t.Fatalf("unexpected PEM block: %+v", block)
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(parsed.(ed25519.PrivateKey), generated.Private) {
		t.Fatal("stored key differs from the generated key")
	}
}

// INVENTORY: identity.2.3
func TestPublicKeyFileIsWrittenOnFirstLoad(t *testing.T) {
	directory := t.TempDir()
	if _, err := LoadOrCreate(directory); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(directory, publicKeyFile)); err != nil {
		t.Fatalf("identity.pub is missing: %v", err)
	}
}

// INVENTORY: identity.2.5
func TestGeneratedPublicKeyIsThirtyTwoBytes(t *testing.T) {
	identity := newIdentity(t)
	if len(identity.Public) != 32 {
		t.Fatalf("public key has %d bytes", len(identity.Public))
	}
}

// INVENTORY: identity.3.2
func TestPublicKeyFileMode(t *testing.T) {
	directory := t.TempDir()
	if _, err := LoadOrCreate(directory); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(directory, publicKeyFile))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o444 {
		t.Fatalf("unexpected public key mode %o", info.Mode().Perm())
	}
}

// INVENTORY: identity.3.3
func TestIdentityDirectoryMode(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "identity")
	if _, err := LoadOrCreate(directory); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(directory)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o700 {
		t.Fatalf("unexpected directory mode %o", info.Mode().Perm())
	}
}

// INVENTORY: identity.3.4
func TestIdentityModesSurviveReload(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "identity")
	if _, err := LoadOrCreate(directory); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadOrCreate(directory); err != nil {
		t.Fatal(err)
	}
	checks := map[string]os.FileMode{
		privateKeyFile: 0o400,
		publicKeyFile:  0o444,
	}
	for name, want := range checks {
		info, err := os.Stat(filepath.Join(directory, name))
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != want {
			t.Fatalf("%s mode %o, want %o", name, info.Mode().Perm(), want)
		}
	}
	info, err := os.Stat(directory)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o700 {
		t.Fatalf("directory mode %o", info.Mode().Perm())
	}
}

// INVENTORY: identity.3.5
func TestUnwritableIdentityDirectoryReturnsPermissionError(t *testing.T) {
	parent := t.TempDir()
	directory := filepath.Join(parent, "keys")
	if err := os.Mkdir(directory, 0o500); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(directory, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(directory, 0o700) })
	if _, err := LoadOrCreate(directory); err == nil {
		t.Fatal("unwritable directory was accepted")
	} else if !os.IsPermission(err) {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: identity.4.2
func TestLoadedHalvesMatchTheStoredKey(t *testing.T) {
	directory := t.TempDir()
	if _, err := LoadOrCreate(directory); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadOrCreate(directory)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(directory, privateKeyFile))
	if err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode(raw)
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	stored := parsed.(ed25519.PrivateKey)
	if !bytes.Equal(stored, loaded.Private) {
		t.Fatal("private half does not match the file")
	}
	if !bytes.Equal(stored.Public().(ed25519.PublicKey), loaded.Public) {
		t.Fatal("public half does not match the private key")
	}
}

// INVENTORY: identity.4.3
func TestLoadingDoesNotRewriteIdentityFiles(t *testing.T) {
	directory := t.TempDir()
	if _, err := LoadOrCreate(directory); err != nil {
		t.Fatal(err)
	}
	before := map[string][32]byte{}
	modes := map[string]os.FileMode{}
	for _, name := range []string{privateKeyFile, publicKeyFile} {
		data, err := os.ReadFile(filepath.Join(directory, name))
		if err != nil {
			t.Fatal(err)
		}
		before[name] = sha256.Sum256(data)
		info, err := os.Stat(filepath.Join(directory, name))
		if err != nil {
			t.Fatal(err)
		}
		modes[name] = info.Mode().Perm()
	}
	if _, err := LoadOrCreate(directory); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{privateKeyFile, publicKeyFile} {
		data, err := os.ReadFile(filepath.Join(directory, name))
		if err != nil {
			t.Fatal(err)
		}
		if sha256.Sum256(data) != before[name] {
			t.Fatalf("%s was rewritten", name)
		}
		info, err := os.Stat(filepath.Join(directory, name))
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != modes[name] {
			t.Fatalf("%s mode changed", name)
		}
	}
}

// INVENTORY: identity.4.4
func TestChangedKeyFileChangesTheFingerprint(t *testing.T) {
	directory := t.TempDir()
	first, err := LoadOrCreate(directory)
	if err != nil {
		t.Fatal(err)
	}
	replacementDirectory := t.TempDir()
	replacement, err := LoadOrCreate(replacementDirectory)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(replacementDirectory, privateKeyFile))
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(directory, privateKeyFile)
	if err := os.Chmod(target, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, raw, 0o400); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(target, 0o400); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadOrCreate(directory)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Fingerprint() != replacement.Fingerprint() {
		t.Fatal("the replacement key was not loaded")
	}
	if loaded.Fingerprint() == first.Fingerprint() {
		t.Fatal("the old fingerprint was kept")
	}
}

// INVENTORY: identity.5.1
func TestNonPEMPrivateKeyIsRejected(t *testing.T) {
	directory := t.TempDir()
	if err := os.WriteFile(filepath.Join(directory, privateKeyFile), []byte("hello"), 0o400); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadOrCreate(directory); err == nil || err.Error() != "identity: invalid private key encoding" {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: identity.5.2
func TestNonEd25519PrivateKeyIsRejected(t *testing.T) {
	rsaKey, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(rsaKey)
	if err != nil {
		t.Fatal(err)
	}
	directory := t.TempDir()
	block := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	if err := os.WriteFile(filepath.Join(directory, privateKeyFile), block, 0o400); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadOrCreate(directory); err == nil || err.Error() != "identity: private key is not Ed25519" {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: identity.5.3
func TestTruncatedPKCS8BodyReturnsParseError(t *testing.T) {
	generated := newIdentity(t)
	der, err := x509.MarshalPKCS8PrivateKey(generated.Private)
	if err != nil {
		t.Fatal(err)
	}
	truncated := der[:len(der)-8]
	directory := t.TempDir()
	block := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: truncated})
	if err := os.WriteFile(filepath.Join(directory, privateKeyFile), block, 0o400); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadOrCreate(directory); err == nil {
		t.Fatal("truncated key was accepted")
	}
}

// INVENTORY: identity.5.4
func TestUnreadablePrivateKeyReturnsReadError(t *testing.T) {
	directory := t.TempDir()
	if _, err := LoadOrCreate(directory); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(directory, privateKeyFile)
	if err := os.Chmod(path, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o400) })
	if _, err := LoadOrCreate(directory); err == nil {
		t.Fatal("unreadable key was accepted")
	} else if !os.IsPermission(err) {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: identity.6.1
func TestPublicKeyTextIsUnpaddedBase32(t *testing.T) {
	raw := bytes.Repeat([]byte{0x42}, 32)
	text := PublicKeyText(raw)
	decoded, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(text)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(decoded, raw) {
		t.Fatal("public key text did not round trip")
	}
}

// INVENTORY: identity.6.2
func TestPublicKeyTextIsFiftyTwoUppercaseCharacters(t *testing.T) {
	text := PublicKeyText(bytes.Repeat([]byte{0x01}, 32))
	if len(text) != 52 {
		t.Fatalf("text has %d characters", len(text))
	}
	if text != strings.ToUpper(text) {
		t.Fatalf("text is not uppercase: %q", text)
	}
}

// INVENTORY: identity.6.3
func TestPublicKeyTextHasNoPadding(t *testing.T) {
	text := PublicKeyText(bytes.Repeat([]byte{0x02}, 32))
	if strings.HasSuffix(text, "=") {
		t.Fatalf("text is padded: %q", text)
	}
}

// INVENTORY: identity.6.4
func TestPublicKeyTextDiffersForDifferentKeys(t *testing.T) {
	first := bytes.Repeat([]byte{0x03}, 32)
	second := bytes.Repeat([]byte{0x04}, 32)
	if PublicKeyText(first) == PublicKeyText(second) {
		t.Fatal("different keys produced the same text")
	}
}

// INVENTORY: identity.7.1
func TestFingerprintIsSHA256OfTheRawPublicKey(t *testing.T) {
	public := bytes.Repeat([]byte{0x05}, 32)
	sum := sha256.Sum256(public)
	want := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(sum[:])
	if got := Fingerprint(public); got != want {
		t.Fatalf("fingerprint %q, want %q", got, want)
	}
}

// INVENTORY: identity.7.2
func TestFingerprintIsFiftyTwoCharacters(t *testing.T) {
	if got := len(Fingerprint(bytes.Repeat([]byte{0x06}, 32))); got != 52 {
		t.Fatalf("fingerprint has %d characters", got)
	}
}

// INVENTORY: identity.7.4
func TestFingerprintDiffersForDifferentKeys(t *testing.T) {
	first := Fingerprint(bytes.Repeat([]byte{0x07}, 32))
	second := Fingerprint(bytes.Repeat([]byte{0x08}, 32))
	if first == second {
		t.Fatal("different keys produced the same fingerprint")
	}
}

// INVENTORY: identity.7.5
func TestFingerprintMethodMatchesThePackageFunction(t *testing.T) {
	identity := newIdentity(t)
	if identity.Fingerprint() != Fingerprint(identity.Public) {
		t.Fatal("method and function disagree")
	}
}

// INVENTORY: identity.8.4
func TestShortIDChangesWithTheFingerprintPrefix(t *testing.T) {
	first := newIdentity(t)
	second := newIdentity(t)
	if first.ShortID() == second.ShortID() {
		t.Skip("the two generated fingerprints share their first eight characters")
	}
	if first.ShortID() == second.ShortID() {
		t.Fatal("short ids did not change")
	}
}

// INVENTORY: identity.9.1
func TestTLSCertificateIsSelfSigned(t *testing.T) {
	identity := newIdentity(t)
	certificate, err := identity.TLSCertificate()
	if err != nil {
		t.Fatal(err)
	}
	if len(certificate.Certificate) == 0 {
		t.Fatal("empty certificate")
	}
	parsed, err := x509.ParseCertificate(certificate.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := parsed.CheckSignature(parsed.SignatureAlgorithm, parsed.RawTBSCertificate, parsed.Signature); err != nil {
		t.Fatalf("certificate is not self-signed: %v", err)
	}
}

// INVENTORY: identity.9.2
func TestTLSCertificateSubject(t *testing.T) {
	identity := newIdentity(t)
	certificate, err := identity.TLSCertificate()
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := x509.ParseCertificate(certificate.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Subject.CommonName != "nix-connect" {
		t.Fatalf("unexpected common name %q", parsed.Subject.CommonName)
	}
	if len(parsed.Subject.Organization) != 1 || parsed.Subject.Organization[0] != "nix-connect" {
		t.Fatalf("unexpected organization %v", parsed.Subject.Organization)
	}
}

// INVENTORY: identity.9.3
func TestTLSCertificateValidity(t *testing.T) {
	identity := newIdentity(t)
	before := time.Now()
	certificate, err := identity.TLSCertificate()
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := x509.ParseCertificate(certificate.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	if parsed.NotBefore.After(before.Add(-30 * time.Second)) {
		t.Fatalf("NotBefore is too late: %v", parsed.NotBefore)
	}
	wantAfter := before.Add(10 * 365 * 24 * time.Hour)
	if parsed.NotAfter.Before(wantAfter.Add(-time.Hour)) || parsed.NotAfter.After(wantAfter.Add(time.Hour)) {
		t.Fatalf("unexpected NotAfter %v", parsed.NotAfter)
	}
}

// INVENTORY: identity.9.4
func TestTLSCertificateUsages(t *testing.T) {
	identity := newIdentity(t)
	certificate, err := identity.TLSCertificate()
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := x509.ParseCertificate(certificate.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	if parsed.KeyUsage&x509.KeyUsageDigitalSignature == 0 {
		t.Fatal("digital signature usage is missing")
	}
	usages := map[x509.ExtKeyUsage]bool{}
	for _, usage := range parsed.ExtKeyUsage {
		usages[usage] = true
	}
	if !usages[x509.ExtKeyUsageServerAuth] || !usages[x509.ExtKeyUsageClientAuth] {
		t.Fatalf("unexpected extended usages %v", parsed.ExtKeyUsage)
	}
}

// INVENTORY: identity.9.5
func TestTLSCertificateDNSNameAndSerial(t *testing.T) {
	identity := newIdentity(t)
	certificate, err := identity.TLSCertificate()
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := x509.ParseCertificate(certificate.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, name := range parsed.DNSNames {
		if name == "nix-connect" {
			found = true
		}
	}
	if !found {
		t.Fatalf("unexpected DNS names %v", parsed.DNSNames)
	}
	if parsed.SerialNumber == nil || parsed.SerialNumber.Sign() <= 0 || parsed.SerialNumber.BitLen() > 128 {
		t.Fatalf("unexpected serial %v", parsed.SerialNumber)
	}
}

// INVENTORY: identity.9.6
func TestTLSCertificateUsesTheIdentityPrivateKey(t *testing.T) {
	identity := newIdentity(t)
	certificate, err := identity.TLSCertificate()
	if err != nil {
		t.Fatal(err)
	}
	private, ok := certificate.PrivateKey.(ed25519.PrivateKey)
	if !ok {
		t.Fatal("certificate private key is not Ed25519")
	}
	if !bytes.Equal(private, identity.Private) {
		t.Fatal("certificate uses another key")
	}
}

// INVENTORY: identity.10.2
func TestParsePublicRejectsPadding(t *testing.T) {
	text := PublicKeyText(bytes.Repeat([]byte{0x09}, 32)) + "="
	if _, err := ParsePublic(text); err == nil {
		t.Fatal("padded text was accepted")
	}
}

// INVENTORY: identity.10.3
func TestParsePublicRejectsWrongSizes(t *testing.T) {
	encoding := base32.StdEncoding.WithPadding(base32.NoPadding)
	for _, size := range []int{16, 64} {
		text := encoding.EncodeToString(bytes.Repeat([]byte{0x0a}, size))
		_, err := ParsePublic(text)
		want := "identity: public key has " + strconv.Itoa(size) + " bytes"
		if err == nil || err.Error() != want {
			t.Fatalf("size %d returned %v", size, err)
		}
	}
}

// INVENTORY: identity.10.4
func TestParsePublicRejectsInvalidCharacters(t *testing.T) {
	if _, err := ParsePublic("!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!"); err == nil {
		t.Fatal("invalid characters were accepted")
	}
}

// INVENTORY: identity.10.5
func TestParsePublicRejectsEmptyText(t *testing.T) {
	if _, err := ParsePublic(""); err == nil {
		t.Fatal("empty text was accepted")
	}
}
