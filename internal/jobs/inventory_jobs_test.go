package jobs

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func newManager(t *testing.T) (*Manager, string) {
	t.Helper()
	directory := t.TempDir()
	manager, err := New(directory)
	if err != nil {
		t.Fatal(err)
	}
	return manager, directory
}

func createJob(t *testing.T, manager *Manager) *Job {
	t.Helper()
	job, err := manager.Create(KindDeploy, "owner", "target")
	if err != nil {
		t.Fatal(err)
	}
	return job
}

func receive(t *testing.T, channel <-chan Event) Event {
	t.Helper()
	select {
	case event := <-channel:
		return event
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for an event")
		return Event{}
	}
}

// INVENTORY: jobs.1.1
func TestJobKinds(t *testing.T) {
	cases := map[Kind]string{
		KindInstall: "install",
		KindDeploy:  "deploy",
		KindUpdate:  "update",
		KindISO:     "iso",
		KindPublish: "publish",
		KindPush:    "push",
	}
	for kind, want := range cases {
		if string(kind) != want {
			t.Fatalf("kind %q, want %q", kind, want)
		}
	}
}

// INVENTORY: jobs.1.2
func TestKindJSON(t *testing.T) {
	for _, kind := range []Kind{KindInstall, KindDeploy, KindUpdate, KindISO, KindPublish, KindPush} {
		data, err := json.Marshal(kind)
		if err != nil {
			t.Fatal(err)
		}
		if string(data) != `"`+string(kind)+`"` {
			t.Fatalf("unexpected JSON %s", data)
		}
	}
}

// INVENTORY: jobs.1.3
func TestDeployJobRecordsItsKind(t *testing.T) {
	job, err := NewMemory().Create(KindDeploy, "owner", "target")
	if err != nil {
		t.Fatal(err)
	}
	if job.Kind != KindDeploy {
		t.Fatalf("unexpected kind %q", job.Kind)
	}
}

// INVENTORY: jobs.2.1
func TestInitialStates(t *testing.T) {
	cases := map[State]string{
		StateQueued:     "queued",
		StatePreparing:  "preparing",
		StateStaged:     "staged",
		StateCopying:    "copying",
		StateHandingOff: "handing_off",
		StateInstalling: "installing",
		StateActivating: "activating",
	}
	for state, want := range cases {
		if string(state) != want {
			t.Fatalf("state %q, want %q", state, want)
		}
	}
}

// INVENTORY: jobs.2.2
func TestConfirmationStates(t *testing.T) {
	cases := map[State]string{
		StateAwaitingConfirmation: "awaiting_confirmation",
		StateConfirming:           "confirming",
		StateVerifying:            "verifying",
		StateSucceeded:            "succeeded",
	}
	for state, want := range cases {
		if string(state) != want {
			t.Fatalf("state %q, want %q", state, want)
		}
	}
}

// INVENTORY: jobs.2.3
func TestTerminalStates(t *testing.T) {
	cases := map[State]string{
		StateFailed:      "failed",
		StateRolledBack:  "rolled_back",
		StateCancelled:   "cancelled",
		StateInterrupted: "interrupted",
	}
	for state, want := range cases {
		if string(state) != want {
			t.Fatalf("state %q, want %q", state, want)
		}
	}
}

// INVENTORY: jobs.2.4
func TestStateJSON(t *testing.T) {
	for _, state := range []State{StateQueued, StateHandingOff, StateAwaitingConfirmation, StateRolledBack} {
		data, err := json.Marshal(state)
		if err != nil {
			t.Fatal(err)
		}
		if string(data) != `"`+string(state)+`"` {
			t.Fatalf("unexpected JSON %s", data)
		}
		if strings.ToLower(string(state)) != string(state) {
			t.Fatalf("state is not lowercase: %q", state)
		}
	}
}

// INVENTORY: jobs.3.1
func TestRecordFields(t *testing.T) {
	manager := NewMemory()
	job := createJob(t, manager)
	updated, err := manager.Update(job.ID, func(job *Job) {
		job.Phase = "copying"
		job.Revision = "rev"
	})
	if err != nil {
		t.Fatal(err)
	}
	if updated.ID == "" || updated.Kind != KindDeploy || updated.Owner != "owner" || updated.Target != "target" {
		t.Fatalf("unexpected fields: %+v", updated)
	}
	if updated.Phase != "copying" || updated.State != StateQueued || updated.Revision != "rev" {
		t.Fatalf("unexpected fields: %+v", updated)
	}
}

// INVENTORY: jobs.3.2
func TestRecordCanaryFields(t *testing.T) {
	manager := NewMemory()
	job := createJob(t, manager)
	deadline := time.Now().Add(time.Minute)
	armed, err := manager.SetCanary(job.ID, "/tmp/canary", deadline)
	if err != nil {
		t.Fatal(err)
	}
	confirmed, err := manager.Confirm(job.ID, "confirmer")
	if err != nil {
		t.Fatal(err)
	}
	if armed.CanaryPath != "/tmp/canary" || !armed.ConfirmDeadline.Equal(deadline) {
		t.Fatalf("unexpected canary: %+v", armed)
	}
	if confirmed.Confirmer != "confirmer" {
		t.Fatalf("unexpected confirmer: %+v", confirmed)
	}
}

// INVENTORY: jobs.3.3
func TestRecordTimestampsAndError(t *testing.T) {
	manager := NewMemory()
	job := createJob(t, manager)
	failed, err := manager.Fail(job.ID, "boom")
	if err != nil {
		t.Fatal(err)
	}
	if failed.Error != "boom" || failed.Created.IsZero() || failed.Updated.IsZero() {
		t.Fatalf("unexpected record: %+v", failed)
	}
}

// INVENTORY: jobs.3.4
func TestRecordOmitsEmptyOptionalFields(t *testing.T) {
	data, err := json.Marshal(Job{ID: "id", Kind: KindDeploy, State: StateQueued})
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"revision", "canaryPath", "previousSystem", "confirmer", "rollback", "error"} {
		if _, found := fields[name]; found {
			t.Fatalf("%s was emitted: %s", name, data)
		}
	}
}

// INVENTORY: jobs.3.5
func TestRecordHasNoLogField(t *testing.T) {
	fields := map[string]any{}
	data, err := json.Marshal(Job{ID: "id"})
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"log", "logRing"} {
		if _, found := fields[name]; found {
			t.Fatalf("%s is a record field", name)
		}
	}
}

// INVENTORY: jobs.4.1
func TestCreateAssignsAHexID(t *testing.T) {
	job := createJob(t, NewMemory())
	if len(job.ID) != 16 || strings.Trim(job.ID, "0123456789abcdef") != "" {
		t.Fatalf("unexpected id %q", job.ID)
	}
}

// INVENTORY: jobs.4.2
func TestCreateIDsDiffer(t *testing.T) {
	manager := NewMemory()
	first := createJob(t, manager)
	second := createJob(t, manager)
	if first.ID == second.ID {
		t.Fatal("ids collided")
	}
}

// INVENTORY: jobs.4.3
func TestCreateInitialState(t *testing.T) {
	job := createJob(t, NewMemory())
	if job.State != StateQueued || !job.Created.Equal(job.Updated) || job.Created.Location() != time.UTC {
		t.Fatalf("unexpected initial job: %+v", job)
	}
}

// INVENTORY: jobs.1.4
func TestNoOtherKindIsProduced(t *testing.T) {
	known := map[string]bool{"jobs.KindInstall": true, "jobs.KindDeploy": true, "jobs.KindUpdate": true, "jobs.KindISO": true, "jobs.KindPublish": true, "jobs.KindPush": true}
	roots := []string{".", "../service", "../deploy", "../httpapi"}
	pattern := regexp.MustCompile(`jobs\.Kind[A-Za-z]+`)
	for _, root := range roots {
		_ = filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
			if err != nil || info.IsDir() || !strings.HasSuffix(path, ".go") {
				return nil
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return nil
			}
			for _, match := range pattern.FindAllString(string(data), -1) {
				if !known[match] {
					t.Errorf("unknown kind %s in %s", match, path)
				}
			}
			return nil
		})
	}
}

// INVENTORY: jobs.17.2
func TestJobWriteIsAtomic(t *testing.T) {
	manager, directory := newManager(t)
	job := createJob(t, manager)
	if _, err := os.Stat(filepath.Join(directory, job.ID+".json")); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(directory)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".job-") {
			t.Fatalf("temporary file left: %s", entry.Name())
		}
	}
}

// INVENTORY: jobs.4.6
func TestCreateReturnsAClone(t *testing.T) {
	manager := NewMemory()
	job, err := manager.Create(KindDeploy, "owner", "target")
	if err != nil {
		t.Fatal(err)
	}
	job.State = StateFailed
	stored, _ := manager.Get(job.ID)
	if stored.State != StateQueued {
		t.Fatalf("stored job changed: %+v", stored)
	}
}

// INVENTORY: jobs.5.2
func TestEmptyListIsNonNil(t *testing.T) {
	list := NewMemory().List()
	if list == nil || len(list) != 0 {
		t.Fatalf("unexpected list %#v", list)
	}
}

// INVENTORY: jobs.5.3
func TestListReturnsClones(t *testing.T) {
	manager := NewMemory()
	job := createJob(t, manager)
	list := manager.List()
	list[0].State = StateFailed
	stored, _ := manager.Get(job.ID)
	if stored.State != StateQueued {
		t.Fatalf("stored job changed: %+v", stored)
	}
}

// INVENTORY: jobs.5.4
func TestNewJobAppearsFirst(t *testing.T) {
	manager := NewMemory()
	createJob(t, manager)
	createJob(t, manager)
	manager.List()
	newest := createJob(t, manager)
	list := manager.List()
	if len(list) == 0 || list[0].ID != newest.ID {
		t.Fatalf("unexpected order: %+v", list)
	}
}

// INVENTORY: jobs.6.1
func TestUpdateRefreshesTheTimestamp(t *testing.T) {
	manager := NewMemory()
	job := createJob(t, manager)
	time.Sleep(time.Millisecond)
	updated, err := manager.Update(job.ID, func(job *Job) { job.Phase = "x" })
	if err != nil {
		t.Fatal(err)
	}
	if updated.Phase != "x" || !updated.Updated.After(job.Created) {
		t.Fatalf("unexpected job: %+v", updated)
	}
}

// INVENTORY: jobs.6.2
func TestUpdatePersists(t *testing.T) {
	manager, directory := newManager(t)
	job := createJob(t, manager)
	if _, err := manager.Update(job.ID, func(job *Job) { job.Phase = "x" }); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(directory, job.ID+".json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"phase": "x"`) {
		t.Fatalf("update was not persisted: %s", data)
	}
}

// INVENTORY: jobs.6.3
func TestUpdateUnknown(t *testing.T) {
	_, err := NewMemory().Update("missing", func(*Job) {})
	if err == nil || err.Error() != `jobs: unknown job "missing"` {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: jobs.6.4
func TestUpdatePublishes(t *testing.T) {
	manager := NewMemory()
	job := createJob(t, manager)
	channel, cancel := manager.Subscribe(job.ID)
	defer cancel()
	if _, err := manager.SetState(job.ID, StateFailed); err != nil {
		t.Fatal(err)
	}
	event := receive(t, channel)
	if event.Type != "job" || event.Job.State != StateFailed {
		t.Fatalf("unexpected event: %+v", event)
	}
}

// INVENTORY: jobs.6.5
func TestUpdateReturnsAClone(t *testing.T) {
	manager := NewMemory()
	job := createJob(t, manager)
	updated, err := manager.Update(job.ID, func(job *Job) { job.Phase = "x" })
	if err != nil {
		t.Fatal(err)
	}
	updated.Phase = "changed"
	stored, _ := manager.Get(job.ID)
	if stored.Phase != "x" {
		t.Fatalf("stored job changed: %+v", stored)
	}
}

// INVENTORY: jobs.7.1
func TestSetStateOnlyChangesState(t *testing.T) {
	manager := NewMemory()
	job := createJob(t, manager)
	if _, err := manager.SetPhase(job.ID, "phase"); err != nil {
		t.Fatal(err)
	}
	updated, err := manager.SetState(job.ID, StateFailed)
	if err != nil {
		t.Fatal(err)
	}
	if updated.State != StateFailed || updated.Phase != "phase" {
		t.Fatalf("unexpected job: %+v", updated)
	}
}

// INVENTORY: jobs.7.2
func TestSetPhaseOnlyChangesPhase(t *testing.T) {
	manager := NewMemory()
	job := createJob(t, manager)
	updated, err := manager.SetPhase(job.ID, "verify")
	if err != nil {
		t.Fatal(err)
	}
	if updated.Phase != "verify" || updated.State != StateQueued {
		t.Fatalf("unexpected job: %+v", updated)
	}
}

// INVENTORY: jobs.7.4
func TestFailKeepsPhaseAndRevision(t *testing.T) {
	manager := NewMemory()
	job := createJob(t, manager)
	if _, err := manager.Update(job.ID, func(job *Job) { job.Phase = "copying"; job.Revision = "rev" }); err != nil {
		t.Fatal(err)
	}
	failed, err := manager.Fail(job.ID, "boom")
	if err != nil {
		t.Fatal(err)
	}
	if failed.Phase != "copying" || failed.Revision != "rev" {
		t.Fatalf("fields were cleared: %+v", failed)
	}
}

// INVENTORY: jobs.7.5
func TestSettersRejectUnknownJobs(t *testing.T) {
	manager := NewMemory()
	if _, err := manager.SetState("missing", StateFailed); err == nil {
		t.Fatal("SetState accepted an unknown job")
	}
	if _, err := manager.SetPhase("missing", "x"); err == nil {
		t.Fatal("SetPhase accepted an unknown job")
	}
	if _, err := manager.Fail("missing", "x"); err == nil {
		t.Fatal("Fail accepted an unknown job")
	}
}

// INVENTORY: jobs.8.1
func TestSetCanaryStoresPathAndDeadline(t *testing.T) {
	manager := NewMemory()
	job := createJob(t, manager)
	deadline := time.Now().Add(time.Minute)
	armed, err := manager.SetCanary(job.ID, "/tmp/c", deadline)
	if err != nil {
		t.Fatal(err)
	}
	if armed.CanaryPath != "/tmp/c" || !armed.ConfirmDeadline.Equal(deadline) {
		t.Fatalf("unexpected canary: %+v", armed)
	}
}

// INVENTORY: jobs.8.2
func TestSetCanaryMovesToAwaitingConfirmation(t *testing.T) {
	manager := NewMemory()
	job := createJob(t, manager)
	armed, err := manager.SetCanary(job.ID, "/tmp/c", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if armed.State != StateAwaitingConfirmation {
		t.Fatalf("unexpected state %q", armed.State)
	}
}

// INVENTORY: jobs.8.3
func TestSetCanaryRefreshesUpdated(t *testing.T) {
	manager := NewMemory()
	job := createJob(t, manager)
	time.Sleep(time.Millisecond)
	armed, err := manager.SetCanary(job.ID, "/tmp/c", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if !armed.Updated.After(job.Updated) {
		t.Fatalf("updated did not advance: %v", armed.Updated)
	}
}

// INVENTORY: jobs.8.4
func TestSecondSetCanaryReplacesValues(t *testing.T) {
	manager := NewMemory()
	job := createJob(t, manager)
	first := time.Now().Add(time.Minute)
	second := time.Now().Add(2 * time.Minute)
	if _, err := manager.SetCanary(job.ID, "/tmp/one", first); err != nil {
		t.Fatal(err)
	}
	armed, err := manager.SetCanary(job.ID, "/tmp/two", second)
	if err != nil {
		t.Fatal(err)
	}
	if armed.CanaryPath != "/tmp/two" || !armed.ConfirmDeadline.Equal(second) {
		t.Fatalf("unexpected canary: %+v", armed)
	}
}

// INVENTORY: jobs.9.3
func TestConfirmPublishesAConfirmedEvent(t *testing.T) {
	manager := NewMemory()
	job := createJob(t, manager)
	if _, err := manager.SetCanary(job.ID, "/tmp/c", time.Time{}); err != nil {
		t.Fatal(err)
	}
	channel, cancel := manager.Subscribe(job.ID)
	defer cancel()
	if _, err := manager.Confirm(job.ID, "confirmer"); err != nil {
		t.Fatal(err)
	}
	event := receive(t, channel)
	if event.Type != "confirmed" {
		t.Fatalf("unexpected event type %q", event.Type)
	}
}

// INVENTORY: jobs.9.4
func TestConfirmPersistsTheConfirmer(t *testing.T) {
	manager, directory := newManager(t)
	job := createJob(t, manager)
	if _, err := manager.SetCanary(job.ID, "/tmp/c", time.Time{}); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Confirm(job.ID, "confirmer"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(directory, job.ID+".json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"confirmer": "confirmer"`) || !strings.Contains(string(data), `"state": "confirming"`) {
		t.Fatalf("unexpected file: %s", data)
	}
}

// INVENTORY: jobs.9.5
func TestSecondConfirmFails(t *testing.T) {
	manager := NewMemory()
	job := createJob(t, manager)
	if _, err := manager.SetCanary(job.ID, "/tmp/c", time.Time{}); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Confirm(job.ID, "one"); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Confirm(job.ID, "two"); err == nil || err.Error() != "jobs: job is not awaiting confirmation" {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: jobs.10.1
func TestConfirmQueuedJob(t *testing.T) {
	manager := NewMemory()
	job := createJob(t, manager)
	if _, err := manager.Confirm(job.ID, "x"); err == nil || err.Error() != "jobs: job is not awaiting confirmation" {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: jobs.10.2
func TestConfirmTerminalJobs(t *testing.T) {
	for _, state := range []State{StateFailed, StateSucceeded} {
		manager := NewMemory()
		job := createJob(t, manager)
		if _, err := manager.SetState(job.ID, state); err != nil {
			t.Fatal(err)
		}
		if _, err := manager.Confirm(job.ID, "x"); err == nil || err.Error() != "jobs: job is not awaiting confirmation" {
			t.Fatalf("state %q: unexpected error: %v", state, err)
		}
	}
}

// INVENTORY: jobs.10.3
func TestRejectedConfirmLeavesTheJobUnchanged(t *testing.T) {
	manager := NewMemory()
	job := createJob(t, manager)
	_, _ = manager.Confirm(job.ID, "x")
	stored, _ := manager.Get(job.ID)
	if stored.State != StateQueued || stored.Confirmer != "" {
		t.Fatalf("job changed: %+v", stored)
	}
}

// INVENTORY: jobs.10.4
func TestConfirmUnknownBeforeStateCheck(t *testing.T) {
	_, err := NewMemory().Confirm("missing", "x")
	if err == nil || err.Error() != `jobs: unknown job "missing"` {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: jobs.11.1
func TestPassedDeadlineIsRejected(t *testing.T) {
	manager := NewMemory()
	job := createJob(t, manager)
	if _, err := manager.SetCanary(job.ID, "/tmp/c", time.Now().Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Confirm(job.ID, "x"); err == nil || err.Error() != "jobs: confirmation deadline has passed" {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: jobs.11.2
func TestZeroDeadlineSkipsTheCheck(t *testing.T) {
	manager := NewMemory()
	job := createJob(t, manager)
	if _, err := manager.SetCanary(job.ID, "/tmp/c", time.Time{}); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Confirm(job.ID, "x"); err != nil {
		t.Fatal(err)
	}
}

// INVENTORY: jobs.11.3
func TestFutureDeadlineAllowsConfirmation(t *testing.T) {
	manager := NewMemory()
	job := createJob(t, manager)
	if _, err := manager.SetCanary(job.ID, "/tmp/c", time.Now().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Confirm(job.ID, "x"); err != nil {
		t.Fatal(err)
	}
}

// INVENTORY: jobs.11.4
func TestDeadlineRejectionKeepsAwaitingConfirmation(t *testing.T) {
	manager := NewMemory()
	job := createJob(t, manager)
	if _, err := manager.SetCanary(job.ID, "/tmp/c", time.Now().Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	_, _ = manager.Confirm(job.ID, "x")
	stored, _ := manager.Get(job.ID)
	if stored.State != StateAwaitingConfirmation {
		t.Fatalf("unexpected state %q", stored.State)
	}
}

// INVENTORY: jobs.12.1
func TestCancelSucceededJob(t *testing.T) {
	manager := NewMemory()
	job := createJob(t, manager)
	if _, err := manager.SetState(job.ID, StateSucceeded); err != nil {
		t.Fatal(err)
	}
	updated, err := manager.Cancel(job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.State != StateSucceeded {
		t.Fatalf("unexpected state %q", updated.State)
	}
}

// INVENTORY: jobs.12.2
func TestCancelFailedJob(t *testing.T) {
	manager := NewMemory()
	job := createJob(t, manager)
	if _, err := manager.SetState(job.ID, StateFailed); err != nil {
		t.Fatal(err)
	}
	updated, err := manager.Cancel(job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.State != StateFailed {
		t.Fatalf("unexpected state %q", updated.State)
	}
}

// INVENTORY: jobs.12.3
func TestCancelCancelledJob(t *testing.T) {
	manager := NewMemory()
	job := createJob(t, manager)
	if _, err := manager.SetState(job.ID, StateCancelled); err != nil {
		t.Fatal(err)
	}
	updated, err := manager.Cancel(job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.State != StateCancelled {
		t.Fatalf("unexpected state %q", updated.State)
	}
}

// INVENTORY: jobs.12.4
func TestCancelActiveJobs(t *testing.T) {
	for _, state := range []State{StateQueued, StateInstalling} {
		manager := NewMemory()
		job := createJob(t, manager)
		if _, err := manager.SetState(job.ID, state); err != nil {
			t.Fatal(err)
		}
		updated, err := manager.Cancel(job.ID)
		if err != nil {
			t.Fatal(err)
		}
		if updated.State != StateCancelled {
			t.Fatalf("state %q was not cancelled: %q", state, updated.State)
		}
	}
}

// INVENTORY: jobs.12.5
func TestCancelUnknownJob(t *testing.T) {
	_, err := NewMemory().Cancel("missing")
	if err == nil || err.Error() != `jobs: unknown job "missing"` {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: jobs.13.2
func TestAppendLogTrimsTrailingNewlines(t *testing.T) {
	manager, directory := newManager(t)
	job := createJob(t, manager)
	manager.AppendLog(job.ID, "line\n\n")
	data, err := os.ReadFile(filepath.Join(directory, job.ID+".log"))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "line\n" {
		t.Fatalf("unexpected log %q", data)
	}
}

// INVENTORY: jobs.13.3
func TestAppendLogIgnoresEmptyLines(t *testing.T) {
	manager, directory := newManager(t)
	job := createJob(t, manager)
	manager.AppendLog(job.ID, "")
	manager.AppendLog(job.ID, "\n")
	if _, err := os.Stat(filepath.Join(directory, job.ID+".log")); !os.IsNotExist(err) {
		t.Fatalf("empty log was written: %v", err)
	}
}

// INVENTORY: jobs.13.4
func TestAppendLogPublishesTheLineAndSnapshot(t *testing.T) {
	manager := NewMemory()
	job := createJob(t, manager)
	channel, cancel := manager.Subscribe(job.ID)
	defer cancel()
	manager.AppendLog(job.ID, "line")
	event := receive(t, channel)
	if event.Type != "log" || event.Line != "line" || event.Job.ID != job.ID {
		t.Fatalf("unexpected event: %+v", event)
	}
}

// INVENTORY: jobs.13.5
func TestAppendLogUnknown(t *testing.T) {
	manager, directory := newManager(t)
	manager.AppendLog("missing", "line")
	entries, err := os.ReadDir(directory)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".log") {
			t.Fatalf("log was written: %s", entry.Name())
		}
	}
}

// INVENTORY: jobs.14.1
func TestLogFilePath(t *testing.T) {
	manager, directory := newManager(t)
	job := createJob(t, manager)
	manager.AppendLog(job.ID, "line")
	if _, err := os.Stat(filepath.Join(directory, job.ID+".log")); err != nil {
		t.Fatal(err)
	}
}

// INVENTORY: jobs.14.2
func TestLogFileMode(t *testing.T) {
	manager, directory := newManager(t)
	job := createJob(t, manager)
	manager.AppendLog(job.ID, "line")
	info, err := os.Stat(filepath.Join(directory, job.ID+".log"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("unexpected mode %o", info.Mode().Perm())
	}
}

// INVENTORY: jobs.14.3
func TestAppendLogOrder(t *testing.T) {
	manager := NewMemory()
	job := createJob(t, manager)
	for _, line := range []string{"one", "two", "three"} {
		manager.AppendLog(job.ID, line)
	}
	lines, err := manager.Log(job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 0 {
		t.Fatalf("unexpected lines %v", lines)
	}
	manager, directory := newManager(t)
	job = createJob(t, manager)
	for _, line := range []string{"one", "two", "three"} {
		manager.AppendLog(job.ID, line)
	}
	data, err := os.ReadFile(filepath.Join(directory, job.ID+".log"))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "one\ntwo\nthree\n" {
		t.Fatalf("unexpected log %q", data)
	}
}

// INVENTORY: jobs.14.5
func TestInMemoryManagerWritesNoLogFile(t *testing.T) {
	working := t.TempDir()
	t.Chdir(working)
	manager := NewMemory()
	job := createJob(t, manager)
	manager.AppendLog(job.ID, "line")
	entries, err := os.ReadDir(working)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("unexpected files %v", entries)
	}
}

// INVENTORY: jobs.15.2
func TestLogOmitsTheTrailingNewline(t *testing.T) {
	manager, _ := newManager(t)
	job := createJob(t, manager)
	manager.AppendLog(job.ID, "line")
	lines, err := manager.Log(job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 1 || lines[0] != "line" {
		t.Fatalf("unexpected lines %v", lines)
	}
}

// INVENTORY: jobs.15.3
func TestMissingLogIsNil(t *testing.T) {
	lines, err := NewMemory().Log("missing")
	if err != nil || lines != nil {
		t.Fatalf("unexpected result %v %v", lines, err)
	}
}

// INVENTORY: jobs.15.4
func TestEmptyLogReturnsOneEmptyLine(t *testing.T) {
	manager, directory := newManager(t)
	job := createJob(t, manager)
	if err := os.WriteFile(filepath.Join(directory, job.ID+".log"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	lines, err := manager.Log(job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 1 || lines[0] != "" {
		t.Fatalf("unexpected lines %v", lines)
	}
}

// INVENTORY: jobs.15.5
func TestUnreadableLogIsAnError(t *testing.T) {
	manager, directory := newManager(t)
	job := createJob(t, manager)
	path := filepath.Join(directory, job.ID+".log")
	if err := os.WriteFile(path, []byte("line\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o600) })
	if _, err := manager.Log(job.ID); !os.IsPermission(err) {
		t.Fatalf("unexpected error: %v", err)
	}
}

// INVENTORY: jobs.16.1
func TestSubscribeBuffer(t *testing.T) {
	channel, cancel := NewMemory().Subscribe("id")
	defer cancel()
	if cap(channel) != 32 {
		t.Fatalf("unexpected buffer %d", cap(channel))
	}
}

// INVENTORY: jobs.16.3
func TestSlowSubscriberDropsEvents(t *testing.T) {
	manager := NewMemory()
	job := createJob(t, manager)
	channel, cancel := manager.Subscribe(job.ID)
	defer cancel()
	done := make(chan struct{})
	go func() {
		for index := 0; index < 40; index++ {
			_, _ = manager.SetPhase(job.ID, "phase")
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("publisher blocked")
	}
	if len(channel) != 32 {
		t.Fatalf("unexpected buffer length %d", len(channel))
	}
}

// INVENTORY: jobs.16.4
func TestCancelClosesTheChannel(t *testing.T) {
	channel, cancel := NewMemory().Subscribe("id")
	cancel()
	if _, open := <-channel; open {
		t.Fatal("channel is still open")
	}
}

// INVENTORY: jobs.16.5
func TestPublishAfterCancelDoesNotPanic(t *testing.T) {
	manager := NewMemory()
	job := createJob(t, manager)
	_, cancel := manager.Subscribe(job.ID)
	cancel()
	if _, err := manager.SetPhase(job.ID, "x"); err != nil {
		t.Fatal(err)
	}
}

// INVENTORY: jobs.16.6
func TestTwoSubscribersReceiveTheSameEvent(t *testing.T) {
	manager := NewMemory()
	job := createJob(t, manager)
	first, cancelFirst := manager.Subscribe(job.ID)
	defer cancelFirst()
	second, cancelSecond := manager.Subscribe(job.ID)
	defer cancelSecond()
	if _, err := manager.SetState(job.ID, StateFailed); err != nil {
		t.Fatal(err)
	}
	if receive(t, first).Job.State != StateFailed || receive(t, second).Job.State != StateFailed {
		t.Fatal("subscribers saw different events")
	}
}

// INVENTORY: jobs.17.3
func TestNoTemporaryJobFileIsLeft(t *testing.T) {
	manager, directory := newManager(t)
	createJob(t, manager)
	entries, err := os.ReadDir(directory)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".job-") {
			t.Fatalf("temporary file left: %s", entry.Name())
		}
	}
}

// INVENTORY: jobs.17.4
func TestJobReload(t *testing.T) {
	manager, directory := newManager(t)
	job := createJob(t, manager)
	if _, err := manager.Update(job.ID, func(job *Job) { job.Phase = "copying"; job.Revision = "rev" }); err != nil {
		t.Fatal(err)
	}
	reopened, err := New(directory)
	if err != nil {
		t.Fatal(err)
	}
	loaded, ok := reopened.Get(job.ID)
	if !ok || loaded.Phase != "copying" || loaded.Revision != "rev" || loaded.Kind != KindDeploy {
		t.Fatalf("unexpected loaded job: %+v", loaded)
	}
}

// INVENTORY: jobs.17.5
func TestReadOnlyJobsDirectoryKeepsMemoryJob(t *testing.T) {
	manager, directory := newManager(t)
	if err := os.Chmod(directory, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(directory, 0o700) })
	job, err := manager.Create(KindDeploy, "owner", "target")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := manager.Get(job.ID); !ok {
		t.Fatal("job is missing from memory")
	}
}

// INVENTORY: jobs.18.2
func TestInterruptedJobError(t *testing.T) {
	manager, directory := newManager(t)
	job := createJob(t, manager)
	if _, err := manager.SetState(job.ID, StateActivating); err != nil {
		t.Fatal(err)
	}
	reopened, err := New(directory)
	if err != nil {
		t.Fatal(err)
	}
	loaded, _ := reopened.Get(job.ID)
	if loaded.Error != "daemon restarted while the job was running" {
		t.Fatalf("unexpected error %q", loaded.Error)
	}
}

// INVENTORY: jobs.18.3
func TestInterruptedJobUpdatedAdvances(t *testing.T) {
	manager, directory := newManager(t)
	job := createJob(t, manager)
	if _, err := manager.SetState(job.ID, StateActivating); err != nil {
		t.Fatal(err)
	}
	before, _ := manager.Get(job.ID)
	time.Sleep(time.Millisecond)
	reopened, err := New(directory)
	if err != nil {
		t.Fatal(err)
	}
	loaded, _ := reopened.Get(job.ID)
	if !loaded.Updated.After(before.Updated) {
		t.Fatalf("updated did not advance: %v", loaded.Updated)
	}
}

// INVENTORY: jobs.18.4
func TestInterruptedStateIsPersisted(t *testing.T) {
	manager, directory := newManager(t)
	job := createJob(t, manager)
	if _, err := manager.SetState(job.ID, StateActivating); err != nil {
		t.Fatal(err)
	}
	if _, err := New(directory); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(directory, job.ID+".json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"state": "interrupted"`) {
		t.Fatalf("unexpected file: %s", data)
	}
}

// INVENTORY: jobs.18.5
func TestTerminalJobsLoadUnchanged(t *testing.T) {
	manager, directory := newManager(t)
	for _, state := range []State{StateSucceeded, StateFailed, StateCancelled} {
		job := createJob(t, manager)
		if _, err := manager.SetState(job.ID, state); err != nil {
			t.Fatal(err)
		}
	}
	reopened, err := New(directory)
	if err != nil {
		t.Fatal(err)
	}
	for _, job := range reopened.List() {
		if job.State == StateInterrupted {
			t.Fatalf("terminal job was interrupted: %+v", job)
		}
	}
}

// INVENTORY: jobs.18.6
func TestUnparsableJobFileIsSkipped(t *testing.T) {
	_, directory := newManager(t)
	if err := os.WriteFile(filepath.Join(directory, "garbage.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	manager, err := New(directory)
	if err != nil {
		t.Fatal(err)
	}
	if manager.List() == nil {
		t.Fatal("list is nil")
	}
}

// INVENTORY: jobs.19.1
func TestLogLineRedactsPassword(t *testing.T) {
	manager, _ := newManager(t)
	job := createJob(t, manager)
	manager.AppendLog(job.ID, "password=hunter2")
	lines, err := manager.Log(job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 1 || lines[0] != "password=[redacted]" {
		t.Fatalf("unexpected lines %v", lines)
	}
}

// INVENTORY: jobs.19.2
func TestRedactionMarker(t *testing.T) {
	manager, _ := newManager(t)
	job := createJob(t, manager)
	manager.AppendLog(job.ID, "password=hunter2")
	lines, _ := manager.Log(job.ID)
	if !strings.Contains(lines[0], "[redacted]") {
		t.Fatalf("line was not redacted: %q", lines[0])
	}
}

// INVENTORY: jobs.19.3
func TestLogEventRedactsTheSecret(t *testing.T) {
	manager := NewMemory()
	job := createJob(t, manager)
	channel, cancel := manager.Subscribe(job.ID)
	defer cancel()
	manager.AppendLog(job.ID, "password=hunter2")
	if strings.Contains(receive(t, channel).Line, "hunter2") {
		t.Fatal("event line carried the secret")
	}
}

// INVENTORY: jobs.19.4
func TestLogIsReadBackRedacted(t *testing.T) {
	manager, directory := newManager(t)
	job := createJob(t, manager)
	manager.AppendLog(job.ID, "password=hunter2")
	reopened, err := New(directory)
	if err != nil {
		t.Fatal(err)
	}
	lines, err := reopened.Log(job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 1 || lines[0] != "password=[redacted]" {
		t.Fatalf("unexpected lines %v", lines)
	}
}

// INVENTORY: jobs.20.1
func TestJobJSONHasNoLogField(t *testing.T) {
	data, err := json.Marshal(Job{ID: "id"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), `"log"`) {
		t.Fatalf("log field present: %s", data)
	}
}

// INVENTORY: jobs.20.2
func TestInMemoryJobHasNoLogLines(t *testing.T) {
	manager := NewMemory()
	job := createJob(t, manager)
	manager.AppendLog(job.ID, "line")
	stored, _ := manager.Get(job.ID)
	data, err := json.Marshal(stored)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), `"line":`) || strings.Contains(string(data), `"log":`) {
		t.Fatalf("log content in the record: %s", data)
	}
}

// INVENTORY: jobs.20.3
func TestLogsLiveOnlyInTheLogFile(t *testing.T) {
	manager, directory := newManager(t)
	job := createJob(t, manager)
	manager.AppendLog(job.ID, "unique-line")
	data, err := os.ReadFile(filepath.Join(directory, job.ID+".json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "unique-line") {
		t.Fatalf("log content duplicated in the job file: %s", data)
	}
}

// INVENTORY: jobs.21.1
func TestNewMemoryDoesNotPersist(t *testing.T) {
	working := t.TempDir()
	t.Chdir(working)
	manager := NewMemory()
	createJob(t, manager)
	entries, err := os.ReadDir(working)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("unexpected files %v", entries)
	}
}

// INVENTORY: jobs.21.2
func TestNewMemoryOperations(t *testing.T) {
	manager := NewMemory()
	job, err := manager.Create(KindDeploy, "owner", "target")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Update(job.ID, func(job *Job) { job.Phase = "x" }); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.SetCanary(job.ID, "/tmp/c", time.Time{}); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Confirm(job.ID, "x"); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Cancel(job.ID); err != nil {
		t.Fatal(err)
	}
}

// INVENTORY: jobs.21.3
func TestNewMemoryCreatesNoFiles(t *testing.T) {
	working := t.TempDir()
	t.Chdir(working)
	manager := NewMemory()
	job := createJob(t, manager)
	manager.AppendLog(job.ID, "line")
	entries, err := os.ReadDir(working)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("unexpected files %v", entries)
	}
}

// INVENTORY: jobs.21.4
func TestNewMemoryLogIsNil(t *testing.T) {
	manager := NewMemory()
	job := createJob(t, manager)
	lines, err := manager.Log(job.ID)
	if err != nil || lines != nil {
		t.Fatalf("unexpected result %v %v", lines, err)
	}
}
