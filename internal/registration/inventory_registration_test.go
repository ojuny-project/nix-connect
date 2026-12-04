package registration

import (
	"encoding/json"
	"errors"
	"testing"
	"time"
)

// INVENTORY: registration.1.1
func TestRecordCarriesTheInstallFields(t *testing.T) {
	record := Record{
		Repository:     "https://example.invalid/flake",
		Branch:         "main",
		Host:           "target",
		InstallMode:    ModePushed,
		UpdatesAllowed: true,
		Reason:         "",
	}
	if record.Repository != "https://example.invalid/flake" || record.Branch != "main" || record.Host != "target" {
		t.Fatalf("unexpected repository fields: %+v", record)
	}
	if record.InstallMode != ModePushed || !record.UpdatesAllowed {
		t.Fatalf("unexpected install fields: %+v", record)
	}
}

// INVENTORY: registration.1.2
func TestRecordCarriesTheConnectionFields(t *testing.T) {
	updated := time.Now().UTC().Round(0)
	record := Record{
		SSHUser:      "ops",
		SSHPort:      2222,
		Account:      "alice",
		LastRevision: "abc",
		UpdatedAt:    updated,
	}
	if record.SSHUser != "ops" || record.SSHPort != 2222 || record.Account != "alice" {
		t.Fatalf("unexpected connection fields: %+v", record)
	}
	if record.LastRevision != "abc" || !record.UpdatedAt.Equal(updated) {
		t.Fatalf("unexpected revision fields: %+v", record)
	}
}

// INVENTORY: registration.1.4
func TestMinimalRecordOmitsOptionalJSONFields(t *testing.T) {
	data, err := json.Marshal(Record{Repository: "repo", Branch: "main", Host: "host"})
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"reason", "sshUser", "sshPort", "account", "lastRevision"} {
		if _, found := fields[name]; found {
			t.Fatalf("%s was emitted for an empty value: %s", name, data)
		}
	}
}

// INVENTORY: registration.1.5
func TestRecordJSONRoundTrip(t *testing.T) {
	original := Record{
		Repository:     "https://example.invalid/flake",
		Branch:         "main",
		Host:           "target",
		InstallMode:    ModeNoCommit,
		UpdatesAllowed: false,
		Reason:         "push-failed",
		SSHUser:        "ops",
		SSHPort:        2222,
		Account:        "alice",
		LastRevision:   "abc",
		UpdatedAt:      time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
	}
	data, err := json.Marshal(original)
	if err != nil {
		t.Fatal(err)
	}
	var decoded Record
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded != original {
		t.Fatalf("round trip changed the record: %+v", decoded)
	}
}

// INVENTORY: registration.2.1
func TestRegisteredWithAllThreeFields(t *testing.T) {
	record := Record{Repository: "repo", Branch: "main", Host: "host"}
	if !record.Registered() {
		t.Fatal("complete record is not registered")
	}
}

// INVENTORY: registration.2.2
func TestRegisteredRequiresEachField(t *testing.T) {
	full := Record{Repository: "repo", Branch: "main", Host: "host"}
	cases := []Record{
		{Repository: "", Branch: full.Branch, Host: full.Host},
		{Repository: full.Repository, Branch: "", Host: full.Host},
		{Repository: full.Repository, Branch: full.Branch, Host: ""},
	}
	for _, record := range cases {
		if record.Registered() {
			t.Fatalf("partial record is registered: %+v", record)
		}
	}
}

// INVENTORY: registration.2.4
func TestRegisteredIgnoresInstallModeAndUpdates(t *testing.T) {
	record := Record{
		Repository:     "repo",
		Branch:         "main",
		Host:           "host",
		InstallMode:    ModeNoCommit,
		UpdatesAllowed: false,
	}
	if !record.Registered() {
		t.Fatal("registered record was rejected because of install mode")
	}
}

// INVENTORY: registration.3.1
func TestValidateUnregisteredReturnsErrNotRegistered(t *testing.T) {
	err := (Record{}).Validate()
	if !errors.Is(err, ErrNotRegistered) {
		t.Fatalf("unexpected error: %v", err)
	}
	if err.Error() != "device is not registered" {
		t.Fatalf("unexpected text %q", err.Error())
	}
}

// INVENTORY: registration.3.2
func TestValidateRejectsNegativeSSHPort(t *testing.T) {
	record := Record{Repository: "repo", Branch: "main", Host: "host", SSHPort: -1}
	if err := record.Validate(); err == nil || err.Error() != "registration: invalid SSH port" {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: registration.3.3
func TestValidateRejectsHighSSHPort(t *testing.T) {
	record := Record{Repository: "repo", Branch: "main", Host: "host", SSHPort: 70000}
	if err := record.Validate(); err == nil || err.Error() != "registration: invalid SSH port" {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: registration.3.4
func TestValidateAcceptsZeroSSHPort(t *testing.T) {
	record := Record{Repository: "repo", Branch: "main", Host: "host", SSHPort: 0}
	if err := record.Validate(); err != nil {
		t.Fatal(err)
	}
}

// INVENTORY: registration.3.5
func TestValidateAcceptsMaxSSHPort(t *testing.T) {
	record := Record{Repository: "repo", Branch: "main", Host: "host", SSHPort: 65535}
	if err := record.Validate(); err != nil {
		t.Fatal(err)
	}
}

// INVENTORY: registration.4.2
func TestApplyClearsAPreviousReason(t *testing.T) {
	record := Record{Reason: "push-failed"}
	record.Apply("repo", "main", "host", true, "", "rev")
	if record.Reason != "" {
		t.Fatalf("reason was retained: %q", record.Reason)
	}
}

// INVENTORY: registration.4.3
func TestApplyStoresRevisionAndTimestamp(t *testing.T) {
	record := Record{}
	before := time.Now().UTC()
	record.Apply("repo", "main", "host", true, "", "abc")
	if record.LastRevision != "abc" {
		t.Fatalf("unexpected revision %q", record.LastRevision)
	}
	if record.UpdatedAt.Before(before) {
		t.Fatalf("timestamp was not refreshed: %v", record.UpdatedAt)
	}
}

// INVENTORY: registration.4.5
func TestApplyOverwritesRepositoryBranchAndHost(t *testing.T) {
	record := Record{Repository: "old", Branch: "old", Host: "old"}
	record.Apply("new", "dev", "host2", true, "", "x")
	if record.Repository != "new" || record.Branch != "dev" || record.Host != "host2" {
		t.Fatalf("old values were kept: %+v", record)
	}
}

// INVENTORY: registration.5.3
func TestUpdateTransitionsRefreshTheTimestamp(t *testing.T) {
	record := Record{}
	record.EnableUpdates()
	first := record.UpdatedAt
	time.Sleep(time.Millisecond)
	record.DisableUpdates("reason")
	if !record.UpdatedAt.After(first) {
		t.Fatalf("DisableUpdates did not refresh the timestamp: %v", record.UpdatedAt)
	}
	second := record.UpdatedAt
	time.Sleep(time.Millisecond)
	record.EnableUpdates()
	if !record.UpdatedAt.After(second) {
		t.Fatalf("EnableUpdates did not refresh the timestamp: %v", record.UpdatedAt)
	}
}

// INVENTORY: registration.5.4
func TestEnableUpdatesIsIdempotentApartFromTime(t *testing.T) {
	record := Record{}
	record.EnableUpdates()
	first := record.UpdatedAt
	time.Sleep(time.Millisecond)
	record.EnableUpdates()
	if record.InstallMode != ModePushed || !record.UpdatesAllowed || record.Reason != "" {
		t.Fatalf("second call changed the record: %+v", record)
	}
	if !record.UpdatedAt.After(first) {
		t.Fatal("timestamp was not refreshed")
	}
}
