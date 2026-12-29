package observations

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"
)

func testState(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "state")
	t.Setenv("XDG_STATE_HOME", dir)
	return dir
}

func begin(t *testing.T, key string, e Evidence) *Ticket {
	t.Helper()
	ticket, err := Begin([]byte(key), true, e)
	if err != nil || ticket == nil {
		t.Fatalf("Begin: %v", err)
	}
	return ticket
}
func read(t *testing.T, key string) *Record {
	t.Helper()
	r, err := Read([]byte(key))
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	return r
}
func success(t *testing.T, ticket *Ticket, c Catalog, e Evidence) {
	t.Helper()
	if err := ticket.Success(c, e); err != nil {
		t.Fatalf("Success: %v", err)
	}
}
func failure(t *testing.T, ticket *Ticket, code string, e Evidence) {
	t.Helper()
	if err := ticket.Fail(code, e); err != nil {
		t.Fatalf("Fail: %v", err)
	}
}
func superseded(t *testing.T, err error) {
	t.Helper()
	if !errors.Is(err, ErrSuperseded) {
		t.Fatalf("expected superseded, got %v", err)
	}
}
func TestLifecycle(t *testing.T) {
	dir := testState(t)
	if ticket, err := Begin([]byte("private key material"), false, Evidence{}); ticket != nil || err != nil {
		t.Fatal("disabled Begin")
	}
	if read(t, "private key material") != nil {
		t.Fatal("unexpected record")
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("disabled/read created state")
	}
	e := Evidence{Execution: "exec1", DaemonEpoch: "epoch1", DaemonAuth: "auth1", OAuthGeneration: "generation1"}
	c := Catalog{ServerVersion: "1", Tools: []Tool{{Name: "z"}, {Name: "a", Title: "A", Description: "desc"}}}
	success(t, begin(t, "private key material", e), c, e)
	first := read(t, "private key material")
	if first == nil || first.Catalog == nil || first.Catalog.Tools[0].Name != "a" || first.Digest == "" || first.ObservedAt.IsZero() || first.CheckedAt.IsZero() {
		t.Fatal("missing sorted catalog or metadata")
	}
	data, err := os.ReadFile(filepath.Join(dir, "wirecmd", "observations-v1", "state.json"))
	if err != nil || bytes.Contains(data, []byte("private key material")) {
		t.Fatal("raw key persisted")
	}
	if bytes.Contains(data, []byte("exec1")) {
		t.Fatal("unkeyed execution fingerprint persisted")
	}
	time.Sleep(time.Millisecond)
	success(t, begin(t, "private key material", e), c, e)
	same := read(t, "private key material")
	if !same.ObservedAt.Equal(first.ObservedAt) || !same.CheckedAt.After(first.CheckedAt) || same.Digest != first.Digest {
		t.Fatal("unchanged catalog changed revision time")
	}
	failure(t, begin(t, "private key material", e), "tool_list_failed", Evidence{})
	failed := read(t, "private key material")
	if failed.Catalog == nil || failed.LastFailure != "tool_list_failed" || !failed.CheckedAt.Equal(same.CheckedAt) {
		t.Fatal("failure lost last good catalog")
	}
	success(t, begin(t, "private key material", e), Catalog{ServerVersion: "1"}, e)
	empty := read(t, "private key material")
	if empty.Catalog == nil || len(empty.Catalog.Tools) != 0 || empty.Digest == first.Digest || empty.LastFailure != "" {
		t.Fatal("empty catalog not recorded")
	}
}
func TestOpportunisticBegin(t *testing.T) {
	dir := testState(t)
	key := []byte("enabled")
	if ticket, err := Begin(key, false, Evidence{}); ticket != nil || err != nil {
		t.Fatal("unarmed Begin")
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("unarmed Begin created state")
	}
	success(t, begin(t, string(key), Evidence{}), Catalog{}, Evidence{})
	if ticket, err := Begin([]byte("other"), false, Evidence{}); ticket != nil || err != nil {
		t.Fatal("unarmed key accepted")
	}
	ticket, err := Begin(key, false, Evidence{})
	if ticket == nil || err != nil {
		t.Fatal("armed key rejected")
	}
	if err := Forget(key); err != nil {
		t.Fatal(err)
	}
	superseded(t, ticket.Success(Catalog{Tools: []Tool{{Name: "late"}}}, Evidence{}))
	if ticket, err := Begin(key, false, Evidence{}); ticket != nil || err != nil {
		t.Fatal("forgotten key rearmed")
	}
}
func TestIdentityAndOrdering(t *testing.T) {
	testState(t)
	a := Evidence{Execution: "one", DaemonEpoch: "epoch", DaemonAuth: "account1", OAuthGeneration: "g1"}
	c := Catalog{Tools: []Tool{{Name: "old"}}}
	success(t, begin(t, "key", a), c, a)
	// Different daemon epochs cannot compare daemon-local HMACs.
	failure(t, begin(t, "key", Evidence{DaemonEpoch: "other", DaemonAuth: "different"}), "offline", Evidence{})
	if r := read(t, "key"); r.Catalog == nil || r.Evidence.DaemonEpoch != a.DaemonEpoch || r.Evidence.DaemonAuth != a.DaemonAuth {
		t.Fatal("incomparable identity discarded or relabeled history")
	}
	failure(t, begin(t, "key", a), "offline", Evidence{DaemonEpoch: "epoch", DaemonAuth: "account2"})
	if r := read(t, "key"); r.Catalog != nil || r.LastFailure != "offline" {
		t.Fatal("known auth mismatch retained catalog")
	}
	success(t, begin(t, "key", a), c, a)
	t1 := begin(t, "key", a)
	t2 := begin(t, "key", a)
	superseded(t, t1.Success(Catalog{Tools: []Tool{{Name: "late"}}}, a))
	if read(t, "key").Catalog.Tools[0].Name != "old" {
		t.Fatal("older ticket replaced catalog")
	}
	success(t, t2, Catalog{Tools: []Tool{{Name: "new"}}}, a)
	superseded(t, t2.Fail("late_failure", a))
	if r := read(t, "key"); r.Catalog.Tools[0].Name != "new" || r.LastFailure != "" {
		t.Fatal("completed ticket reused")
	}
	failure(t, begin(t, "key", Evidence{Execution: "two"}), "unavailable", Evidence{})
	if read(t, "key").Catalog != nil {
		t.Fatal("execution mismatch retained catalog")
	}
}
func TestOAuthRevocationAndForget(t *testing.T) {
	testState(t)
	e := Evidence{OAuthGeneration: "g1"}
	c := Catalog{Tools: []Tool{{Name: "old"}}}
	success(t, begin(t, "a", e), c, e)
	success(t, begin(t, "b", Evidence{OAuthGeneration: "g2"}), c, Evidence{OAuthGeneration: "g2"})
	ticket := begin(t, "a", e)
	if err := InvalidateOAuth("g1"); err != nil {
		t.Fatal(err)
	}
	superseded(t, ticket.Success(c, e))
	if read(t, "a").Catalog != nil || read(t, "b").Catalog == nil {
		t.Fatal("revocation scope")
	}
	if _, err := Begin([]byte("a"), true, e); err == nil {
		t.Fatal("revoked generation accepted")
	}
	late := begin(t, "b", Evidence{OAuthGeneration: "g2"})
	if err := Forget([]byte("b")); err != nil {
		t.Fatal(err)
	}
	superseded(t, late.Success(c, Evidence{OAuthGeneration: "g2"}))
	if read(t, "b") != nil {
		t.Fatal("forgotten ticket restored record")
	}
}
func TestInvalidateKeepsEnabled(t *testing.T) {
	testState(t)
	c := Catalog{Tools: []Tool{{Name: "old"}}}
	success(t, begin(t, "key", Evidence{}), c, Evidence{})
	late := begin(t, "key", Evidence{})
	if err := Invalidate([]byte("key")); err != nil {
		t.Fatal(err)
	}
	superseded(t, late.Success(c, Evidence{}))
	r := read(t, "key")
	if r == nil || r.Catalog != nil || r.LastFailure != "" {
		t.Fatal("invalidation did not preserve only enablement")
	}
	success(t, begin(t, "key", Evidence{}), Catalog{Tools: []Tool{{Name: "new"}}}, Evidence{})
	if read(t, "key").Catalog.Tools[0].Name != "new" {
		t.Fatal("enabled key did not update")
	}
}
func TestCheck(t *testing.T) {
	dir := testState(t)
	key := []byte("key")
	a := Evidence{Execution: "exec", DaemonEpoch: "epoch", DaemonAuth: "one"}
	if err := Check(key, a); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("Check created state")
	}
	success(t, begin(t, string(key), a), Catalog{Tools: []Tool{{Name: "old"}}}, a)
	late := begin(t, string(key), a)
	path := filepath.Join(dir, "wirecmd", "observations-v1", "state.json")
	check, err := BeginCheck(key)
	if err != nil || check == nil {
		t.Fatal("check reservation failed")
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := check.Apply(Evidence{DaemonEpoch: "other", DaemonAuth: "two"}); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(path)
	if err != nil || bytes.Equal(before, after) {
		t.Fatal("check order was not recorded")
	}
	if read(t, string(key)).Catalog == nil {
		t.Fatal("incomparable evidence discarded catalog")
	}
	if r := read(t, string(key)); r.Evidence.DaemonEpoch != a.DaemonEpoch || r.Evidence.DaemonAuth != a.DaemonAuth {
		t.Fatal("check relabeled historical catalog")
	}
	b := Evidence{Execution: "exec", DaemonEpoch: "epoch", DaemonAuth: "two"}
	if err := Check(key, b); err != nil {
		t.Fatal(err)
	}
	superseded(t, late.Success(Catalog{Tools: []Tool{{Name: "late"}}}, a))
	if r := read(t, string(key)); r == nil || r.Catalog != nil || r.Evidence.DaemonAuth != "two" {
		t.Fatal("known mismatch did not invalidate")
	}
	ticket, err := Begin(key, false, b)
	if err != nil || ticket == nil {
		t.Fatal("capture was disarmed")
	}
	success(t, ticket, Catalog{Tools: []Tool{{Name: "new"}}}, b)
	if err := InvalidateOAuth("revoked"); err != nil {
		t.Fatal(err)
	}
	if err := Check(key, Evidence{OAuthGeneration: "revoked"}); err != nil {
		t.Fatal(err)
	}
	if read(t, string(key)).Catalog != nil {
		t.Fatal("revoked generation did not suppress catalog")
	}
}
func TestPendingEvidenceAndCheckOrder(t *testing.T) {
	testState(t)
	key := []byte("key")
	a := Evidence{Execution: "exec", DaemonEpoch: "epoch", DaemonAuth: "one"}
	b := Evidence{Execution: "exec", DaemonEpoch: "epoch", DaemonAuth: "two"}
	pending := begin(t, string(key), a)
	if err := Check(key, b); err != nil {
		t.Fatal(err)
	}
	superseded(t, pending.Success(Catalog{Tools: []Tool{{Name: "old"}}}, a))
	if r := read(t, string(key)); r.Catalog != nil || r.Evidence.DaemonAuth != "two" {
		t.Fatal("pending evidence was not invalidated")
	}
	check, err := BeginCheck(key)
	if err != nil || check == nil {
		t.Fatal("check reservation failed")
	}
	newer := begin(t, string(key), a)
	success(t, newer, Catalog{Tools: []Tool{{Name: "new"}}}, a)
	superseded(t, check.Apply(b))
	if r := read(t, string(key)); r.Catalog == nil || r.Catalog.Tools[0].Name != "new" {
		t.Fatal("late check invalidated newer catalog")
	}
	first, err := BeginCheck(key)
	if err != nil {
		t.Fatal(err)
	}
	second, err := BeginCheck(key)
	if err != nil {
		t.Fatal(err)
	}
	if err := second.Apply(a); err != nil {
		t.Fatal(err)
	}
	superseded(t, first.Apply(b))
}

func TestIncomparableCheckDoesNotSupplyObservationIdentity(t *testing.T) {
	testState(t)
	key := []byte("key")
	pending := begin(t, string(key), Evidence{})
	check, err := BeginCheck(key)
	if err != nil || check == nil {
		t.Fatal("check reservation failed")
	}
	if err := check.Apply(Evidence{OAuthGeneration: "unrelated"}); err != nil {
		t.Fatal(err)
	}
	success(t, pending, Catalog{Tools: []Tool{{Name: "observed"}}}, Evidence{})
	if r := read(t, string(key)); r.Catalog == nil || r.Evidence.OAuthGeneration != "" {
		t.Fatal("newer incomparable check supplied identity to catalog")
	}
}

func TestRevokingOldCheckPreservesNewGeneration(t *testing.T) {
	testState(t)
	key := []byte("key")
	old := Evidence{OAuthGeneration: "old-generation"}
	current := Evidence{OAuthGeneration: "current-generation"}
	catalog := Catalog{Tools: []Tool{{Name: "observed"}}}
	success(t, begin(t, string(key), old), catalog, old)
	if err := Check(key, old); err != nil {
		t.Fatal(err)
	}
	success(t, begin(t, string(key), current), catalog, current)
	pending := begin(t, string(key), current)
	if err := InvalidateOAuth(old.OAuthGeneration); err != nil {
		t.Fatal(err)
	}
	if r := read(t, string(key)); r.Catalog == nil || r.Evidence.OAuthGeneration != current.OAuthGeneration {
		t.Fatal("revoking an old generation erased the current catalog")
	}
	success(t, pending, catalog, current)
}
func TestMissingKeyWithState(t *testing.T) {
	testState(t)
	begin(t, "key", Evidence{})
	path, _ := directory()
	if err := os.Remove(filepath.Join(path, "key")); err != nil {
		t.Fatal(err)
	}
	if _, err := Read([]byte("key")); err == nil {
		t.Fatal("missing key with existing state accepted")
	}
	if _, err := Begin([]byte("key"), false, Evidence{}); err == nil {
		t.Fatal("missing key treated as unarmed")
	}
}
func TestUnsafeState(t *testing.T) {
	testState(t)
	ticket := begin(t, "key", Evidence{})
	if err := ticket.Fail("secret token value", Evidence{}); err == nil {
		t.Fatal("invalid code accepted")
	}
	path, _ := directory()
	stateFile := filepath.Join(path, "state.json")
	if err := os.Chmod(stateFile, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := Read([]byte("key")); err == nil {
		t.Fatal("public file accepted")
	}
	if err := os.Remove(stateFile); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(stateFile, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Read([]byte("key")); err == nil {
		t.Fatal("FIFO accepted")
	}
	if err := os.Remove(stateFile); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(path, "key"), stateFile); err != nil {
		t.Fatal(err)
	}
	if _, err := Read([]byte("key")); err == nil {
		t.Fatal("symlink accepted")
	}
	if err := os.Chmod(path, 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := Begin([]byte("key"), true, Evidence{}); err == nil {
		t.Fatal("public directory accepted")
	}
}
func TestConcurrentWriters(t *testing.T) {
	testState(t)
	const n = 20
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			key := fmt.Sprintf("key-%d", i)
			ticket, err := Begin([]byte(key), true, Evidence{})
			if err == nil {
				err = ticket.Success(Catalog{Tools: []Tool{{Name: key}}}, Evidence{})
			}
			if err != nil {
				errs <- err
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	for i := 0; i < n; i++ {
		if r := read(t, fmt.Sprintf("key-%d", i)); r == nil || r.Catalog == nil {
			t.Fatal("lost concurrent write")
		}
	}
}

// The helper uses the same state directory to exercise process-level locking.
func TestProcessWriter(t *testing.T) {
	if key := os.Getenv("OBS_TEST_CHILD"); key != "" {
		ticket := begin(t, key, Evidence{})
		success(t, ticket, Catalog{Tools: []Tool{{Name: key}}}, Evidence{})
		return
	}
	testState(t)
	const count = 4
	var commands []*exec.Cmd
	for i := 0; i < count; i++ {
		cmd := exec.Command(os.Args[0], "-test.run=^TestProcessWriter$")
		cmd.Env = append(os.Environ(), fmt.Sprintf("OBS_TEST_CHILD=child-%d", i))
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		commands = append(commands, cmd)
	}
	for _, cmd := range commands {
		if err := cmd.Wait(); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < count; i++ {
		if r := read(t, fmt.Sprintf("child-%d", i)); r == nil || r.Catalog == nil {
			t.Fatal("child record missing")
		}
	}
}

func TestBeginMatching(t *testing.T) {
	key := []byte("notification-key")
	evidence := Evidence{Execution: "execution", DaemonEpoch: "epoch", DaemonAuth: "auth", OAuthGeneration: "generation"}
	if ticket, pending, err := BeginMatching(key, evidence); ticket != nil || pending || err != nil {
		t.Fatalf("missing store: %v %v %v", ticket, pending, err)
	}
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	catalog := Catalog{Tools: []Tool{{Name: "old"}}}
	success(t, begin(t, string(key), evidence), catalog, evidence)
	for _, other := range []Evidence{{}, {Execution: "other", DaemonEpoch: "epoch", DaemonAuth: "auth", OAuthGeneration: "generation"}, {Execution: "execution", DaemonEpoch: "other", DaemonAuth: "auth", OAuthGeneration: "generation"}, {Execution: "execution", DaemonEpoch: "epoch", DaemonAuth: "other", OAuthGeneration: "generation"}, {Execution: "execution", DaemonEpoch: "epoch", DaemonAuth: "auth", OAuthGeneration: "other"}} {
		ticket, pending, err := BeginMatching(key, other)
		if ticket != nil || pending || err != nil {
			t.Fatalf("mismatch: %v %v %v", ticket, pending, err)
		}
	}
	if r := read(t, string(key)); r.Catalog == nil || r.Catalog.Tools[0].Name != "old" {
		t.Fatal("mismatch invalidated catalog")
	}
	explicit := begin(t, string(key), evidence)
	if ticket, pending, err := BeginMatching(key, evidence); ticket != nil || !pending || err != nil {
		t.Fatalf("pending explicit: %v %v %v", ticket, pending, err)
	}
	success(t, explicit, catalog, evidence)
	ticket, pending, err := BeginMatching(key, evidence)
	if ticket == nil || pending || err != nil {
		t.Fatalf("match: %v %v %v", ticket, pending, err)
	}
	newer := begin(t, string(key), evidence)
	superseded(t, ticket.Success(Catalog{Tools: []Tool{{Name: "late"}}}, evidence))
	success(t, newer, catalog, evidence)
	ticket, _, err = BeginMatching(key, evidence)
	if ticket == nil || err != nil {
		t.Fatal(err)
	}
	if err := Forget(key); err != nil {
		t.Fatal(err)
	}
	superseded(t, ticket.Success(catalog, evidence))
	if ticket, pending, err := BeginMatching(key, evidence); ticket != nil || pending || err != nil {
		t.Fatalf("forgotten: %v %v %v", ticket, pending, err)
	}
}
