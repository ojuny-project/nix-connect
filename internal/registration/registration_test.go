package registration

import "testing"

// INVENTORY: limitations.6.1
// INVENTORY: limitations.6.4
// INVENTORY: registration.1.3
// INVENTORY: registration.2.3
// INVENTORY: registration.4.1
// INVENTORY: registration.4.4
// INVENTORY: registration.5.2
func TestTransitions(t *testing.T) {
	var record Record
	if record.Registered() {
		t.Fatal("empty record is registered")
	}
	record.Apply("https://example.invalid/flake", "main", "host", true, "", "abc")
	if record.InstallMode != ModePushed || !record.UpdatesAllowed || record.Reason != "" {
		t.Fatalf("unexpected pushed record: %+v", record)
	}
	record.Apply("https://example.invalid/flake", "main", "host", false, "no-commit", "")
	if record.InstallMode != ModeNoCommit || record.UpdatesAllowed || record.Reason != "no-commit" {
		t.Fatalf("unexpected no-commit record: %+v", record)
	}
	record.EnableUpdates()
	if !record.UpdatesAllowed || record.InstallMode != ModePushed {
		t.Fatalf("updates were not enabled: %+v", record)
	}
	record.DisableUpdates("push-failed")
	if record.UpdatesAllowed || record.Reason != "push-failed" {
		t.Fatalf("updates were not disabled: %+v", record)
	}
}

func TestValidate(t *testing.T) {
	var record Record
	if err := record.Validate(); err == nil {
		t.Fatal("empty record validated")
	}
	record.Apply("https://example.invalid/flake", "main", "host", true, "", "")
	if err := record.Validate(); err != nil {
		t.Fatal(err)
	}
	record.SSHPort = 70000
	if err := record.Validate(); err == nil {
		t.Fatal("invalid SSH port validated")
	}
}

func TestAutomaticBranchRegistration(t *testing.T) {
	var record Record
	record.Repository = "path:/repo"
	record.Host = "host"
	record.BranchAuto = true
	if !record.Registered() {
		t.Fatal("automatic registration is not registered")
	}
	if err := record.Validate(); err != nil {
		t.Fatal(err)
	}
	record.Apply("path:/repo", "device", "host", true, "", "")
	if record.BranchAuto {
		t.Fatal("explicit apply kept the automatic branch flag")
	}
}

// INVENTORY: registration.5.1
func TestNoCommitReason(t *testing.T) {
	var record Record
	record.Apply("https://example.invalid/flake", "main", "host", false, "push-failed", "")
	if record.InstallMode != ModeNoCommit || record.UpdatesAllowed || record.Reason != "push-failed" {
		t.Fatalf("unexpected no-commit record: %+v", record)
	}
	record.EnableUpdates()
	if record.InstallMode != ModePushed || !record.UpdatesAllowed || record.Reason != "" {
		t.Fatalf("updates were not enabled: %+v", record)
	}
}
