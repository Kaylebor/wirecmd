package skillinstall

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"syscall"
)

// Registration identifies one generated skill installation. Directory is
// relative to Base. Configuration and trust paths describe its discovery context.
type Registration struct {
	Scope           string `json:"scope"`
	Base            string `json:"base"`
	Directory       string `json:"directory"`
	GlobalConfig    string `json:"global_config,omitempty"`
	TrustedBoundary string `json:"trusted_boundary,omitempty"`
}

type registrationState struct {
	Version       int                     `json:"version"`
	Registrations map[string]Registration `json:"registrations"`
}

var errRegistry = errors.New("private skill registration state is unavailable or unsafe")

func registrationID(r Registration) (string, error) {
	if (r.Scope != "global" && r.Scope != "project") || !filepath.IsAbs(r.Base) || filepath.Clean(r.Base) != r.Base || !filepath.IsLocal(r.Directory) || filepath.Clean(r.Directory) != r.Directory {
		return "", errRegistry
	}
	for _, path := range []string{r.GlobalConfig, r.TrustedBoundary} {
		if path != "" && (!filepath.IsAbs(path) || filepath.Clean(path) != path) {
			return "", errRegistry
		}
	}
	data, _ := json.Marshal([]string{r.Scope, r.Base, r.Directory})
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

func registryOwned(info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Uid == uint32(os.Geteuid())
}

// registryRoot opens only private Wirecmd state. The directory itself is the
// registry lock inode. Reads never create state.
func registryRoot(create bool) (*os.Root, *os.File, error) {
	base := os.Getenv("XDG_STATE_HOME")
	if !filepath.IsAbs(base) {
		home, err := os.UserHomeDir()
		if err != nil || !filepath.IsAbs(home) {
			return nil, nil, errRegistry
		}
		base = filepath.Join(home, ".local", "state")
	}
	// Resolve the state base, which may have system symlink ancestors such
	// as /var on macOS. Private descendants are checked separately below.
	if create {
		if err := os.MkdirAll(base, 0700); err != nil {
			return nil, nil, errRegistry
		}
	}
	resolved, err := filepath.EvalSymlinks(base)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, fs.ErrNotExist
	}
	if err != nil {
		return nil, nil, errRegistry
	}
	base = resolved
	parent := filepath.Join(base, "wirecmd")
	path := filepath.Join(parent, "skill-registrations-v1")
	if create {
		if err := os.Mkdir(parent, 0700); err != nil && !errors.Is(err, fs.ErrExist) {
			return nil, nil, errRegistry
		}
	}
	info, err := os.Lstat(parent)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, fs.ErrNotExist
	}
	if err != nil || !info.IsDir() || !registryOwned(info) || info.Mode().Perm()&0022 != 0 {
		return nil, nil, errRegistry
	}
	if create {
		if err := os.Mkdir(path, 0700); err != nil && !errors.Is(err, fs.ErrExist) {
			return nil, nil, errRegistry
		}
	}
	info, err = os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, fs.ErrNotExist
	}
	if err != nil || !info.IsDir() || !registryOwned(info) || info.Mode().Perm() != 0700 {
		return nil, nil, errRegistry
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, nil, errRegistry
	}
	file, err := root.OpenFile(".", os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		root.Close()
		return nil, nil, errRegistry
	}
	actual, err := file.Stat()
	if err != nil || !os.SameFile(info, actual) {
		file.Close()
		root.Close()
		return nil, nil, errRegistry
	}
	return root, file, nil
}

func registryClose(root *os.Root, file *os.File) {
	_ = syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
	_ = file.Close()
	_ = root.Close()
}

func registryLoad(root *os.Root) (registrationState, error) {
	state := registrationState{Version: 1, Registrations: map[string]Registration{}}
	info, err := root.Lstat("registrations.json")
	if errors.Is(err, fs.ErrNotExist) {
		return state, nil
	}
	if err != nil || !info.Mode().IsRegular() || !registryOwned(info) || info.Mode().Perm() != 0600 {
		return state, errRegistry
	}
	f, err := root.OpenFile("registrations.json", os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return state, errRegistry
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil || !os.SameFile(info, actual) {
		return state, errRegistry
	}
	data, err := io.ReadAll(io.LimitReader(f, 4<<20+1))
	if err != nil || len(data) > 4<<20 {
		return state, errRegistry
	}
	if json.Unmarshal(data, &state) != nil || state.Version != 1 || state.Registrations == nil {
		return state, errRegistry
	}
	for id, r := range state.Registrations {
		key, err := registrationID(r)
		if err != nil || key != id {
			return state, errRegistry
		}
	}
	return state, nil
}

func registrySave(root *os.Root, state registrationState) error {
	data, err := json.Marshal(state)
	if err != nil || len(data) > 4<<20 {
		return errRegistry
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return errRegistry
	}
	name := ".tmp-" + hex.EncodeToString(nonce[:])
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return errRegistry
	}
	defer root.Remove(name)
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil || closeErr != nil {
		return errRegistry
	}
	if root.Rename(name, "registrations.json") != nil {
		return errRegistry
	}
	dir, err := root.Open(".")
	if err != nil {
		return errRegistry
	}
	defer dir.Close()
	if dir.Sync() != nil {
		return errRegistry
	}
	return nil
}

func updateRegistration(r Registration, remove bool) error {
	id, err := registrationID(r)
	if err != nil {
		return err
	}
	root, file, err := registryRoot(!remove)
	if remove && errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer registryClose(root, file)
	if syscall.Flock(int(file.Fd()), syscall.LOCK_EX) != nil {
		return errRegistry
	}
	state, err := registryLoad(root)
	if err != nil {
		return err
	}
	if remove {
		if _, ok := state.Registrations[id]; !ok {
			return nil
		}
		delete(state.Registrations, id)
	} else {
		if old, ok := state.Registrations[id]; ok && old == r {
			return nil
		}
		state.Registrations[id] = r
	}
	return registrySave(root, state)
}

// Register records a successful installation. Callers holding LockRegistration
// may register without acquiring the target lock again.
func Register(r Registration) error { return updateRegistration(r, false) }

// ForgetRegistration removes only the registry entry for this target.
func ForgetRegistration(r Registration) error { return updateRegistration(r, true) }

// Registrations lists the current entries without creating state.
func Registrations() ([]Registration, error) {
	root, file, err := registryRoot(false)
	if errors.Is(err, fs.ErrNotExist) {
		return []Registration{}, nil
	}
	if err != nil {
		return nil, err
	}
	defer registryClose(root, file)
	if syscall.Flock(int(file.Fd()), syscall.LOCK_SH) != nil {
		return nil, errRegistry
	}
	state, err := registryLoad(root)
	if err != nil {
		return nil, err
	}
	keys := make([]string, 0, len(state.Registrations))
	for key := range state.Registrations {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	result := make([]Registration, 0, len(keys))
	for _, key := range keys {
		result = append(result, state.Registrations[key])
	}
	return result, nil
}

// LockRegistration serializes operations on one target across processes. Lock
// files are retained so concurrent callers always lock the same inode.
func LockRegistration(r Registration, create bool) (func(), error) {
	unlock, _, err := lockRegistration(r, create, false)
	return unlock, err
}

// TryLockRegistration attempts to lock an existing target without waiting.
// A busy target returns acquired=false and a nil error.
func TryLockRegistration(r Registration) (unlock func(), acquired bool, err error) {
	return lockRegistration(r, false, true)
}

func lockRegistration(r Registration, create, nonblocking bool) (func(), bool, error) {
	id, err := registrationID(r)
	if err != nil {
		return nil, false, err
	}
	root, dir, err := registryRoot(create)
	if err != nil {
		return nil, false, err
	}
	name := "target-" + id + ".lock"
	flags := os.O_RDWR | syscall.O_NOFOLLOW | syscall.O_NONBLOCK
	if create {
		flags |= os.O_CREATE
	}
	f, err := root.OpenFile(name, flags, 0600)
	if err != nil {
		registryClose(root, dir)
		if errors.Is(err, fs.ErrNotExist) {
			return nil, false, fs.ErrNotExist
		}
		return nil, false, errRegistry
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || !registryOwned(info) || info.Mode().Perm() != 0600 {
		f.Close()
		registryClose(root, dir)
		return nil, false, errRegistry
	}
	mode := syscall.LOCK_EX
	if nonblocking {
		mode |= syscall.LOCK_NB
	}
	err = syscall.Flock(int(f.Fd()), mode)
	registryClose(root, dir)
	if err != nil {
		f.Close()
		if nonblocking && errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, false, nil
		}
		return nil, false, errRegistry
	}
	return func() { _ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN); _ = f.Close() }, true, nil
}
