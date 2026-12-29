// Package observations stores private, historical MCP catalog observations.
// Keys and evidence must never contain credentials or materialized URLs.
package observations

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"syscall"
	"time"
)

type Tool struct {
	Name        string `json:"name"`
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
}

type Catalog struct {
	ServerVersion string `json:"server_version,omitempty"`
	Tools         []Tool `json:"tools"`
}

// Evidence is opaque. DaemonAuth is comparable only within DaemonEpoch.
// OAuthGeneration is a random credential record identifier, never a token.
type Evidence struct {
	Execution       string `json:"execution,omitempty"`
	DaemonEpoch     string `json:"daemon_epoch,omitempty"`
	DaemonAuth      string `json:"daemon_auth,omitempty"`
	OAuthGeneration string `json:"oauth_generation,omitempty"`
}

type Record struct {
	Catalog     *Catalog  `json:"catalog,omitempty"`
	Evidence    Evidence  `json:"evidence"`
	ObservedAt  time.Time `json:"observed_at,omitempty"`
	CheckedAt   time.Time `json:"checked_at,omitempty"`
	Digest      string    `json:"digest,omitempty"`
	LastFailure string    `json:"last_failure,omitempty"`
}

type entry struct {
	Record
	Sequence        uint64   `json:"sequence"`
	ListOrder       uint64   `json:"list_order,omitempty"`
	CheckOrder      uint64   `json:"check_order,omitempty"`
	AppliedCheck    uint64   `json:"applied_check,omitempty"`
	PendingEvidence Evidence `json:"pending_evidence"`
	CheckEvidence   Evidence `json:"check_evidence"`
}

type state struct {
	Version  int               `json:"version"`
	Sequence uint64            `json:"sequence"`
	Entries  map[string]*entry `json:"entries"`
	Revoked  map[string]bool   `json:"revoked,omitempty"`
}

type Ticket struct {
	id       string
	sequence uint64
	evidence Evidence
}

type CheckTicket struct {
	id       string
	sequence uint64
}

// ErrSuperseded means a newer operation or invalidation displaced a ticket.
var ErrSuperseded = errors.New("observation superseded")

var errState = errors.New("private observation state is unavailable or unsafe")
var errInput = errors.New("invalid observation metadata")
var codePattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

const maxState = 64 << 20

func directory() (string, error) {
	base := os.Getenv("XDG_STATE_HOME")
	if !filepath.IsAbs(base) {
		home, err := os.UserHomeDir()
		if err != nil || !filepath.IsAbs(home) {
			return "", errState
		}
		base = filepath.Join(home, ".local", "state")
	}
	return filepath.Join(base, "wirecmd", "observations-v1"), nil
}

func owned(info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Uid == uint32(os.Geteuid())
}

// openStore never creates files for reads. The directory inode is also the lock.
func openStore(create bool) (*os.Root, *os.File, error) {
	path, err := directory()
	if err != nil {
		return nil, nil, errState
	}
	if create {
		parent := filepath.Dir(path)
		if err := os.MkdirAll(filepath.Dir(parent), 0700); err != nil {
			return nil, nil, errState
		}
		if err := os.Mkdir(parent, 0700); err != nil && !errors.Is(err, fs.ErrExist) {
			return nil, nil, errState
		}
	}
	parent, err := os.Lstat(filepath.Dir(path))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, fs.ErrNotExist
	}
	if err != nil || !parent.IsDir() || !owned(parent) || parent.Mode().Perm()&0022 != 0 {
		return nil, nil, errState
	}
	if create {
		if err := os.Mkdir(path, 0700); err != nil && !errors.Is(err, fs.ErrExist) {
			return nil, nil, errState
		}
	}
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, fs.ErrNotExist
	}
	if err != nil || !info.IsDir() || !owned(info) || info.Mode().Perm() != 0700 {
		return nil, nil, errState
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, nil, errState
	}
	lock, err := root.OpenFile(".", os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		root.Close()
		return nil, nil, errState
	}
	actual, err := lock.Stat()
	if err != nil || !os.SameFile(info, actual) {
		lock.Close()
		root.Close()
		return nil, nil, errState
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			break
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) || time.Now().After(deadline) {
			lock.Close()
			root.Close()
			return nil, nil, errState
		}
		time.Sleep(10 * time.Millisecond)
	}
	return root, lock, nil
}

func closeStore(root *os.Root, lock *os.File) {
	_ = syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	_ = lock.Close()
	_ = root.Close()
}

func readFile(root *os.Root, name string) ([]byte, error) {
	info, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fs.ErrNotExist
	}
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || !owned(info) {
		return nil, errState
	}
	file, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, errState
	}
	defer file.Close()
	actual, err := file.Stat()
	if err != nil || !os.SameFile(info, actual) {
		return nil, errState
	}
	data, err := io.ReadAll(io.LimitReader(file, maxState+1))
	if err != nil || len(data) > maxState {
		return nil, errState
	}
	return data, nil
}

func writeFile(root *os.Root, name string, data []byte) error {
	if len(data) > maxState {
		return errState
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return errState
	}
	temp := ".tmp-" + hex.EncodeToString(nonce[:])
	f, err := root.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return errState
	}
	defer root.Remove(temp)
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil || closeErr != nil {
		return errState
	}
	if err := root.Rename(temp, name); err != nil {
		return errState
	}
	dir, err := root.Open(".")
	if err != nil {
		return errState
	}
	defer dir.Close()
	if err := dir.Sync(); err != nil {
		return errState
	}
	return nil
}

func load(root *os.Root, create bool) ([]byte, *state, error) {
	key, err := readFile(root, "key")
	if errors.Is(err, fs.ErrNotExist) {
		if _, e := readFile(root, "state.json"); !errors.Is(e, fs.ErrNotExist) {
			return nil, nil, errState
		}
		if !create {
			return nil, nil, fs.ErrNotExist
		}
		key = make([]byte, 32)
		if _, e := rand.Read(key); e != nil {
			return nil, nil, errState
		}
		if e := writeFile(root, "key", key); e != nil {
			return nil, nil, e
		}
	} else if err != nil || len(key) != 32 {
		return nil, nil, errState
	}
	data, err := readFile(root, "state.json")
	if errors.Is(err, fs.ErrNotExist) {
		return key, &state{Version: 1, Entries: map[string]*entry{}, Revoked: map[string]bool{}}, nil
	}
	if err != nil {
		return nil, nil, errState
	}
	var s state
	if json.Unmarshal(data, &s) != nil || s.Version != 1 || s.Entries == nil {
		return nil, nil, errState
	}
	for _, e := range s.Entries {
		if e == nil {
			return nil, nil, errState
		}
	}
	if s.Revoked == nil {
		s.Revoked = map[string]bool{}
	}
	return key, &s, nil
}

func save(root *os.Root, s *state) error {
	data, err := json.Marshal(s)
	if err != nil {
		return errState
	}
	return writeFile(root, "state.json", data)
}

func keyID(secret, key []byte) string {
	h := hmac.New(sha256.New, secret)
	_, _ = h.Write([]byte("key\x00"))
	_, _ = h.Write(key)
	return hex.EncodeToString(h.Sum(nil))
}

// Evidence supplied by callers is never persisted as an unkeyed execution
// fingerprint. The daemon authentication value is already an ephemeral HMAC.
func privateEvidence(secret []byte, e Evidence) Evidence {
	if e.Execution != "" {
		h := hmac.New(sha256.New, secret)
		_, _ = h.Write([]byte("execution\x00"))
		_, _ = h.Write([]byte(e.Execution))
		e.Execution = hex.EncodeToString(h.Sum(nil))
	}
	return e
}

func mismatch(a, b Evidence) bool {
	return (a.Execution != "" && b.Execution != "" && a.Execution != b.Execution) ||
		(a.DaemonEpoch != "" && a.DaemonEpoch == b.DaemonEpoch && a.DaemonAuth != "" && b.DaemonAuth != "" && a.DaemonAuth != b.DaemonAuth) ||
		(a.OAuthGeneration != "" && b.OAuthGeneration != "" && a.OAuthGeneration != b.OAuthGeneration)
}

// Begin reserves an order before contacting the provider. When enable is false,
// only an existing enabled key is captured, without creating any state.
// A known identity mismatch discards the old catalog even if the request fails.
func Begin(key []byte, enable bool, evidence Evidence) (*Ticket, error) {
	if len(key) == 0 {
		return nil, errInput
	}
	root, lock, err := openStore(enable)
	if errors.Is(err, fs.ErrNotExist) && !enable {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer closeStore(root, lock)
	secret, s, err := load(root, enable)
	if errors.Is(err, fs.ErrNotExist) && !enable {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	id := keyID(secret, key)
	if !enable && s.Entries[id] == nil {
		return nil, nil
	}
	storedEvidence := privateEvidence(secret, evidence)
	if evidence.OAuthGeneration != "" && s.Revoked[evidence.OAuthGeneration] {
		return nil, errInput
	}
	return reserve(root, secret, s, id, evidence, storedEvidence)
}

// BeginMatching reserves a notification refresh only for an existing complete
// catalog with exactly the same identity evidence. Pending lists take priority.
// It never creates or invalidates observations.
func BeginMatching(key []byte, evidence Evidence) (*Ticket, bool, error) {
	if len(key) == 0 {
		return nil, false, errInput
	}
	root, lock, err := openStore(false)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	defer closeStore(root, lock)
	secret, s, err := load(root, false)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	id := keyID(secret, key)
	e := s.Entries[id]
	storedEvidence := privateEvidence(secret, evidence)
	if e == nil || e.Catalog == nil || storedEvidence != e.Evidence ||
		(evidence.OAuthGeneration != "" && s.Revoked[evidence.OAuthGeneration]) {
		return nil, false, nil
	}
	if e.Sequence != 0 {
		return nil, true, nil
	}
	ticket, err := reserve(root, secret, s, id, evidence, storedEvidence)
	return ticket, false, err
}

func reserve(root *os.Root, secret []byte, s *state, id string, evidence, storedEvidence Evidence) (*Ticket, error) {
	if s.Sequence == ^uint64(0) {
		return nil, errState
	}
	s.Sequence++
	e := s.Entries[id]
	if e == nil {
		e = &entry{}
		s.Entries[id] = e
	}
	if mismatch(e.Evidence, storedEvidence) {
		e.Record = Record{Evidence: storedEvidence}
	} else if e.Catalog == nil {
		e.Evidence = combine(e.Evidence, storedEvidence)
	}
	e.PendingEvidence = storedEvidence
	e.Sequence = s.Sequence
	e.ListOrder = s.Sequence
	// This list supersedes all previously applied checks for ordering purposes.
	e.AppliedCheck = 0
	e.CheckEvidence = Evidence{}
	if err := save(root, s); err != nil {
		return nil, err
	}
	return &Ticket{id: id, sequence: s.Sequence, evidence: evidence}, nil
}

// Read returns nil when no observation state exists for the key.
func Read(key []byte) (*Record, error) {
	if len(key) == 0 {
		return nil, errInput
	}
	root, lock, err := openStore(false)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer closeStore(root, lock)
	secret, s, err := load(root, false)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if e := s.Entries[keyID(secret, key)]; e != nil {
		return &e.Record, nil
	}
	return nil, nil
}

func (t *Ticket) update(fn func([]byte, *state, *entry) error) error {
	if t == nil {
		return nil
	}
	root, lock, err := openStore(false)
	if errors.Is(err, fs.ErrNotExist) {
		return ErrSuperseded
	}
	if err != nil {
		return err
	}
	defer closeStore(root, lock)
	secret, s, err := load(root, false)
	if errors.Is(err, fs.ErrNotExist) {
		return ErrSuperseded
	}
	if err != nil {
		return err
	}
	e := s.Entries[t.id]
	if e == nil || e.Sequence != t.sequence {
		return ErrSuperseded
	}
	if err := fn(secret, s, e); err != nil {
		return err
	}
	return save(root, s)
}

func combine(a, b Evidence) Evidence {
	if b.Execution == "" {
		b.Execution = a.Execution
	}
	if b.DaemonEpoch == "" && b.DaemonAuth == "" {
		b.DaemonEpoch = a.DaemonEpoch
		b.DaemonAuth = a.DaemonAuth
	}
	if b.OAuthGeneration == "" {
		b.OAuthGeneration = a.OAuthGeneration
	}
	return b
}

// Success records a complete catalog, including an empty one.
func (t *Ticket) Success(catalog Catalog, evidence Evidence) error {
	if t == nil {
		return nil
	}
	catalog.Tools = append([]Tool{}, catalog.Tools...)
	sort.Slice(catalog.Tools, func(i, j int) bool { return catalog.Tools[i].Name < catalog.Tools[j].Name })
	for i, tool := range catalog.Tools {
		if tool.Name == "" || (i > 0 && catalog.Tools[i-1].Name == tool.Name) {
			return errInput
		}
	}
	encoded, err := json.Marshal(catalog.Tools)
	if err != nil {
		return errInput
	}
	sum := sha256.Sum256(encoded)
	digest := hex.EncodeToString(sum[:])
	evidence = combine(t.evidence, evidence)
	return t.update(func(secret []byte, s *state, e *entry) error {
		evidence = privateEvidence(secret, evidence)
		if evidence.OAuthGeneration != "" && s.Revoked[evidence.OAuthGeneration] {
			return ErrSuperseded
		}
		if e.AppliedCheck > t.sequence && mismatch(e.CheckEvidence, evidence) {
			return ErrSuperseded
		}
		now := time.Now().UTC()
		if e.Digest != digest || mismatch(e.Evidence, evidence) || e.Catalog == nil || e.Catalog.ServerVersion != catalog.ServerVersion {
			e.ObservedAt = now
		}
		e.Catalog = &catalog
		e.Evidence = evidence
		e.Digest = digest
		e.CheckedAt = now
		e.LastFailure = ""
		e.Sequence = 0
		e.PendingEvidence = Evidence{}
		return nil
	})
}

// Fail records only a stable error code and keeps the last applicable catalog.
// Evidence learned during initialization can invalidate an older catalog.
func (t *Ticket) Fail(code string, evidence Evidence) error {
	if t == nil {
		return nil
	}
	if !codePattern.MatchString(code) {
		return errInput
	}
	evidence = combine(t.evidence, evidence)
	return t.update(func(secret []byte, s *state, e *entry) error {
		evidence = privateEvidence(secret, evidence)
		if evidence.OAuthGeneration != "" && s.Revoked[evidence.OAuthGeneration] {
			return ErrSuperseded
		}
		if e.AppliedCheck > t.sequence && mismatch(e.CheckEvidence, evidence) {
			return ErrSuperseded
		}
		if mismatch(e.Evidence, evidence) {
			e.Record = Record{Evidence: evidence}
		} else if e.Catalog == nil {
			e.Evidence = combine(e.Evidence, evidence)
		}
		e.LastFailure = code
		e.Sequence = 0
		e.PendingEvidence = Evidence{}
		return nil
	})
}

// InvalidateOAuth prevents obsolete in-flight tickets from restoring a logged-out generation.
func InvalidateOAuth(generation string) error {
	if generation == "" {
		return errInput
	}
	root, lock, err := openStore(false)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer closeStore(root, lock)
	_, s, err := load(root, false)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if s.Revoked[generation] {
		return nil
	}
	s.Revoked[generation] = true
	for _, e := range s.Entries {
		if e.Evidence.OAuthGeneration == generation {
			e.Record = Record{}
		}
		if e.PendingEvidence.OAuthGeneration == generation {
			e.PendingEvidence = Evidence{}
			e.Sequence = 0
		}
		if e.CheckEvidence.OAuthGeneration == generation {
			e.CheckEvidence = Evidence{}
			e.AppliedCheck = 0
		}
	}
	return save(root, s)
}

// Forget removes a key and invalidates outstanding tickets for it.
func Forget(key []byte) error {
	if len(key) == 0 {
		return errInput
	}
	root, lock, err := openStore(false)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer closeStore(root, lock)
	secret, s, err := load(root, false)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	id := keyID(secret, key)
	if s.Entries[id] == nil {
		return nil
	}
	delete(s.Entries, id)
	return save(root, s)
}

// Invalidate clears a known-inapplicable observation and cancels outstanding
// tickets while keeping the key enabled for subsequent discovery.
func Invalidate(key []byte) error {
	if len(key) == 0 {
		return errInput
	}
	root, lock, err := openStore(false)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer closeStore(root, lock)
	secret, s, err := load(root, false)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	e := s.Entries[keyID(secret, key)]
	if e == nil {
		return nil
	}
	*e = entry{}
	return save(root, s)
}

// BeginCheck reserves the order of a non-list request. It does not enable
// capture or displace a pending list request. Call before contacting upstream.
func BeginCheck(key []byte) (*CheckTicket, error) {
	if len(key) == 0 {
		return nil, errInput
	}
	root, lock, err := openStore(false)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer closeStore(root, lock)
	secret, s, err := load(root, false)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	id := keyID(secret, key)
	e := s.Entries[id]
	if e == nil {
		return nil, nil
	}
	if s.Sequence == ^uint64(0) {
		return nil, errState
	}
	s.Sequence++
	e.CheckOrder = s.Sequence
	if err := save(root, s); err != nil {
		return nil, err
	}
	return &CheckTicket{id: id, sequence: s.Sequence}, nil
}

// Apply invalidates an observation on a known identity change. A late check
// cannot invalidate a newer list or check. Incomparable evidence is ignored.
func (t *CheckTicket) Apply(evidence Evidence) error {
	if t == nil {
		return nil
	}
	root, lock, err := openStore(false)
	if errors.Is(err, fs.ErrNotExist) {
		return ErrSuperseded
	}
	if err != nil {
		return err
	}
	defer closeStore(root, lock)
	secret, s, err := load(root, false)
	if errors.Is(err, fs.ErrNotExist) {
		return ErrSuperseded
	}
	if err != nil {
		return err
	}
	e := s.Entries[t.id]
	if e == nil || e.CheckOrder != t.sequence || e.ListOrder > t.sequence {
		return ErrSuperseded
	}
	evidence = privateEvidence(secret, evidence)
	revoked := evidence.OAuthGeneration != "" && s.Revoked[evidence.OAuthGeneration]
	if mismatch(e.Evidence, evidence) || revoked {
		e.Record = Record{Evidence: evidence}
	} else if e.Catalog == nil {
		e.Evidence = combine(e.Evidence, evidence)
	}
	if mismatch(e.PendingEvidence, evidence) || revoked {
		e.Sequence = 0
		e.PendingEvidence = Evidence{}
	}
	e.CheckEvidence = evidence
	e.AppliedCheck = t.sequence
	e.CheckOrder = 0
	return save(root, s)
}

// Check performs an immediate check when no upstream request separates
// reservation and application. Use BeginCheck for asynchronous operations.
func Check(key []byte, evidence Evidence) error {
	t, err := BeginCheck(key)
	if err != nil {
		return err
	}
	if t == nil {
		return nil
	}
	return t.Apply(evidence)
}
