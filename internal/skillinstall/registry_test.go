package skillinstall

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestRegistrationLifecycle(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	t.Setenv("XDG_STATE_HOME", state)
	list, err := Registrations()
	if err != nil || len(list) != 0 {
		t.Fatalf("initial: %v %v", list, err)
	}
	if _, err := os.Stat(state); !os.IsNotExist(err) {
		t.Fatal("read created state")
	}
	base := canonicalTempDir(t)
	r := Registration{Scope: "project", Base: base, Directory: ".agents/skills", GlobalConfig: filepath.Join(base, "config.kdl"), TrustedBoundary: base}
	unlock, err := LockRegistration(r, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := Register(r); err != nil {
		t.Fatal(err)
	}
	unlock()
	r.GlobalConfig = filepath.Join(base, "other.kdl")
	if err := Register(r); err != nil {
		t.Fatal(err)
	}
	list, err = Registrations()
	if err != nil || len(list) != 1 || list[0] != r {
		t.Fatalf("updated: %v %v", list, err)
	}
	if err := ForgetRegistration(r); err != nil {
		t.Fatal(err)
	}
	list, err = Registrations()
	if err != nil || len(list) != 0 {
		t.Fatalf("forgotten: %v %v", list, err)
	}
}

func TestRegistrationConcurrent(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	base := canonicalTempDir(t)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			r := Registration{Scope: "project", Base: filepath.Join(base, string(rune('a'+i))), Directory: ".agents/skills"}
			if err := Register(r); err != nil {
				t.Error(err)
			}
		}(i)
	}
	wg.Wait()
	list, err := Registrations()
	if err != nil || len(list) != 20 {
		t.Fatalf("concurrent: %d %v", len(list), err)
	}
	r := list[0]
	unlock, err := LockRegistration(r, true)
	if err != nil {
		t.Fatal(err)
	}
	acquired := make(chan struct{})
	go func() {
		release, err := LockRegistration(r, false)
		if err != nil {
			t.Error(err)
			close(acquired)
			return
		}
		release()
		close(acquired)
	}()
	select {
	case <-acquired:
		t.Fatal("target lock did not block")
	case <-time.After(30 * time.Millisecond):
	}
	unlock()
	select {
	case <-acquired:
	case <-time.After(3 * time.Second):
		t.Fatal("target lock did not release")
	}
}

func TestRegistrationRejectsUnsafeState(t *testing.T) {
	state := t.TempDir()
	t.Setenv("XDG_STATE_HOME", state)
	r := Registration{Scope: "global", Base: t.TempDir(), Directory: ".agents/skills"}
	if err := Register(r); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(state, "wirecmd", "skill-registrations-v1", "registrations.json")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(outside, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, path); err != nil {
		t.Fatal(err)
	}
	if _, err := Registrations(); err == nil {
		t.Fatal("accepted symlink")
	}
	if err := Register(r); err == nil {
		t.Fatal("replaced symlink")
	}
	data, err := os.ReadFile(outside)
	if err != nil || string(data) != "keep" {
		t.Fatal("modified symlink target")
	}
}

func TestRemoveManagedOnly(t *testing.T) {
	base := canonicalTempDir(t)
	target := filepath.Join(".agents", "skills", "wirecmd")
	if state, err := Publish(base, target, []byte("original"), false); err != nil || state != "current" {
		t.Fatalf("publish: %s %v", state, err)
	}
	path := filepath.Join(base, target, "SKILL.md")
	if err := os.WriteFile(path, []byte("edited"), 0600); err != nil {
		t.Fatal(err)
	}
	if state, err := Remove(base, target); err != nil || state != "unmanaged" {
		t.Fatalf("modified: %s %v", state, err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := Publish(base, target, []byte("original"), false); err != nil {
		t.Fatal(err)
	}
	if state, err := Remove(base, target); err != nil || state != "missing" {
		t.Fatalf("remove: %s %v", state, err)
	}
}

func TestRegistrationRootDirectoryAndSymlinkAncestor(t *testing.T) {
	actual := t.TempDir()
	link := filepath.Join(t.TempDir(), "state-link")
	if err := os.Symlink(actual, link); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_STATE_HOME", filepath.Join(link, "state"))
	r := Registration{Scope: "project", Base: t.TempDir(), Directory: "."}
	unlock, err := LockRegistration(r, true)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	if err := Register(r); err != nil {
		t.Fatal(err)
	}
	list, err := Registrations()
	if err != nil || len(list) != 1 || list[0] != r {
		t.Fatalf("registration: %v %v", list, err)
	}
}

func TestTryLockRegistration(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	r := Registration{Scope: "project", Base: t.TempDir(), Directory: "."}
	unlock, err := LockRegistration(r, true)
	if err != nil {
		t.Fatal(err)
	}
	if release, ok, err := TryLockRegistration(r); err != nil || ok || release != nil {
		t.Fatalf("busy: %v %v", ok, err)
	}
	unlock()
	release, ok, err := TryLockRegistration(r)
	if err != nil || !ok || release == nil {
		t.Fatalf("available: %v %v", ok, err)
	}
	release()
}
