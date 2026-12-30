// Package skillpackages manages private, retained skill revisions and their published links.
package skillpackages

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/Kaylebor/wirecmd/internal/skillmetadata"
)

type Owner struct{ Scope, Anchor, Family, Provider, Name string }
type Package struct {
	SourceID, Revision, Version, Description, ProviderVersion string
	GuidanceVersion                                           int `json:",omitempty"`
}

// GuidanceVersion identifies the managed body note used in new publications.
const GuidanceVersion = 1

type Status struct {
	State   string
	Package *Package
	Digest  string
	// Path is the canonical revision's SKILL.md, independent of the published link.
	Path string
}

type manifest struct {
	Format      int
	Owner       Owner
	Destination string
	Package     Package
	Digest      string
}

type location struct {
	dest, namespace string
}

func locate(base, rel string, owner Owner) (location, error) {
	if !filepath.IsAbs(base) || filepath.Clean(base) != base || owner.Anchor != base {
		return location{}, errors.New("owner anchor must be the canonical base directory")
	}
	canonical, err := filepath.EvalSymlinks(base)
	if err != nil {
		return location{}, err
	}
	if canonical != base {
		return location{}, errors.New("base is not canonical")
	}
	if !filepath.IsLocal(rel) || filepath.Clean(rel) != rel {
		return location{}, errors.New("skills directory must be a clean relative path")
	}
	if !validName(owner.Name) || reservedName(owner.Name) ||
		owner.Scope == "" || owner.Family == "" || owner.Provider == "" {
		return location{}, errors.New("invalid skill owner")
	}
	state, err := stateHome()
	if err != nil {
		return location{}, err
	}
	dest := filepath.Join(base, rel, owner.Name)
	identity, err := json.Marshal(struct {
		Owner       Owner
		Destination string
	}{owner, dest})
	if err != nil {
		return location{}, err
	}
	sum := sha256.Sum256(identity)
	return location{dest, filepath.Join(state, "wirecmd", "skill-packages-v1", hex.EncodeToString(sum[:]))}, nil
}

func reservedName(name string) bool {
	return name == "wirecmd" || name == "wirecmd-project"
}

func validName(name string) bool {
	if len(name) == 0 || len(name) > 64 || name[0] == '-' || name[len(name)-1] == '-' || strings.Contains(name, "--") {
		return false
	}
	for _, c := range name {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
			return false
		}
	}
	return true
}

// Resolve existing ancestors of the state home, while leaving private
// Wirecmd directories subject to the no-symlink checks in directory.
func stateHome() (string, error) {
	state := os.Getenv("XDG_STATE_HOME")
	if !filepath.IsAbs(state) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		state = filepath.Join(home, ".local", "state")
	}
	state = filepath.Clean(state)
	var missing []string
	for {
		_, err := os.Lstat(state)
		if err == nil {
			resolved, err := filepath.EvalSymlinks(state)
			if err != nil {
				return "", err
			}
			for i := len(missing) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, missing[i])
			}
			return resolved, nil
		}
		if !errors.Is(err, fs.ErrNotExist) || state == string(filepath.Separator) {
			return "", err
		}
		missing = append(missing, filepath.Base(state))
		state = filepath.Dir(state)
	}
}

// directory opens each component without accepting symlinks. Only publication
// creates directories. The returned descriptor also identifies the lock inode.
func directory(path string, create bool) (*os.File, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, errors.New("invalid directory path")
	}
	root, err := os.OpenRoot(string(filepath.Separator))
	if err != nil {
		return nil, err
	}
	defer root.Close()
	current := root
	for _, part := range strings.Split(strings.TrimPrefix(path, string(filepath.Separator)), string(filepath.Separator)) {
		if part == "" {
			continue
		}
		info, err := current.Lstat(part)
		if errors.Is(err, fs.ErrNotExist) && create {
			if err := current.Mkdir(part, 0700); err != nil && !errors.Is(err, fs.ErrExist) {
				if current != root {
					current.Close()
				}
				return nil, err
			}
			info, err = current.Lstat(part)
		}
		if err != nil {
			if current != root {
				current.Close()
			}
			return nil, err
		}
		if !info.IsDir() {
			if current != root {
				current.Close()
			}
			return nil, errors.New("directory component is not a real directory")
		}
		next, err := current.OpenRoot(part)
		if current != root {
			current.Close()
		}
		if err != nil {
			return nil, err
		}
		file, err := next.Open(".")
		if err != nil {
			next.Close()
			return nil, err
		}
		actual, err := file.Stat()
		file.Close()
		if err != nil || !os.SameFile(info, actual) {
			next.Close()
			return nil, errors.New("directory changed during inspection")
		}
		current = next
	}
	if current == root {
		return os.Open(string(filepath.Separator))
	}
	file, err := current.Open(".")
	current.Close()
	return file, err
}

func lock(file *os.File, mode int) (func(), error) {
	if err := syscall.Flock(int(file.Fd()), mode); err != nil {
		return nil, err
	}
	return func() { _ = syscall.Flock(int(file.Fd()), syscall.LOCK_UN) }, nil
}

// Inspect is read-only. State is missing, current, unmanaged, or modified.
func Inspect(base, relativeSkillsDir string, owner Owner) (Status, error) {
	loc, err := locate(base, relativeSkillsDir, owner)
	if err != nil {
		return Status{}, err
	}
	dir, err := directory(filepath.Dir(loc.dest), false)
	if errors.Is(err, fs.ErrNotExist) {
		return Status{State: "missing"}, nil
	}
	if err != nil {
		return Status{}, err
	}
	defer dir.Close()
	unlock, err := lock(dir, syscall.LOCK_SH)
	if err != nil {
		return Status{}, err
	}
	defer unlock()
	return inspect(loc, owner)
}

func inspect(loc location, owner Owner) (Status, error) {
	info, err := os.Lstat(loc.dest)
	if errors.Is(err, fs.ErrNotExist) {
		return Status{State: "missing"}, nil
	}
	if err != nil {
		return Status{}, err
	}
	if info.Mode()&os.ModeSymlink == 0 {
		return Status{State: "unmanaged"}, nil
	}
	link, err := os.Readlink(loc.dest)
	if err != nil {
		return Status{}, err
	}
	// Only links of the exact form produced for this owner can be managed.
	rel, err := filepath.Rel(loc.namespace, link)
	parts := strings.Split(rel, string(filepath.Separator))
	if err != nil || !filepath.IsAbs(link) || len(parts) != 2 || parts[1] != owner.Name || !validID(parts[0]) || link != filepath.Join(loc.namespace, parts[0], owner.Name) {
		return Status{State: "unmanaged"}, nil
	}
	rev := filepath.Join(loc.namespace, parts[0])
	dir, err := directory(rev, false)
	if err != nil {
		return Status{State: "modified"}, nil
	}
	dir.Close()
	mf, err := readRegular(filepath.Join(rev, "manifest.json"))
	if err != nil {
		return Status{State: "modified"}, nil
	}
	var m manifest
	if json.Unmarshal(mf, &m) != nil || m.Format != 1 || m.Owner != owner || m.Destination != loc.dest {
		return Status{State: "modified"}, nil
	}
	digest, err := tree(filepath.Join(rev, owner.Name), "", "")
	if err != nil || digest != m.Digest {
		return Status{State: "modified"}, nil
	}
	path := filepath.Join(rev, owner.Name, "SKILL.md")
	if _, err := readRegular(path); err != nil {
		return Status{State: "modified"}, nil
	}
	return Status{State: "current", Package: &m.Package, Digest: digest, Path: path}, nil
}

func validID(s string) bool {
	if len(s) != 32 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil && strings.ToLower(s) == s
}

func randomID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// Publish copies a validated source tree into a new private revision. Previous
// revisions remain available even after replacement or removal.
func Publish(base, relativeSkillsDir string, owner Owner, sourceDir string, metadata Package, protected ...string) (result Status, resultErr error) {
	defer func() {
		if resultErr != nil && containsProtected([]byte(resultErr.Error()), protected) {
			resultErr = errors.New("protected skill publication failed")
		}
		if p := result.Package; p != nil && (containsProtected([]byte(p.SourceID), protected) ||
			containsProtected([]byte(p.Revision), protected) || containsProtected([]byte(p.Version), protected) ||
			containsProtected([]byte(p.Description), protected) || containsProtected([]byte(p.ProviderVersion), protected)) {
			result, resultErr = Status{}, errors.New("skill metadata contains a protected value")
		}
	}()
	loc, err := locate(base, relativeSkillsDir, owner)
	if err != nil {
		return Status{}, err
	}
	for _, field := range []string{loc.dest, loc.namespace, owner.Scope, owner.Anchor, owner.Family, owner.Provider, owner.Name} {
		if containsProtected([]byte(field), protected) {
			return Status{}, errors.New("skill location contains a protected value")
		}
	}
	dir, err := directory(filepath.Dir(loc.dest), true)
	if err != nil {
		return Status{}, err
	}
	defer dir.Close()
	unlock, err := lock(dir, syscall.LOCK_EX)
	if err != nil {
		return Status{}, err
	}
	defer unlock()
	status, err := inspect(loc, owner)
	if err != nil || (status.State != "missing" && status.State != "current") {
		return status, err
	}
	// Do not place a copy inside its own source tree.
	source, err := filepath.Abs(sourceDir)
	if err != nil {
		return Status{}, err
	}
	sourceHandle, err := directory(source, false)
	if err != nil {
		return Status{}, err
	}
	sourceHandle.Close()
	rel, err := filepath.Rel(source, loc.namespace)
	if err != nil || rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))) {
		return Status{}, errors.New("state directory must be outside source")
	}
	ns, err := directory(loc.namespace, true)
	if err != nil {
		return Status{}, err
	}
	info, err := ns.Stat()
	ns.Close()
	if err != nil {
		return Status{}, err
	}
	if info.Mode().Perm()&0077 != 0 {
		return Status{}, errors.New("skill package state directory must be private")
	}
	id, err := randomID()
	if err != nil {
		return Status{}, err
	}
	rev := filepath.Join(loc.namespace, id)
	if err := os.Mkdir(rev, 0700); err != nil {
		return Status{}, err
	}
	published := false
	defer func() {
		if !published {
			resultErr = errors.Join(resultErr, os.RemoveAll(rev))
		}
	}()
	digest, err := tree(source, filepath.Join(rev, owner.Name), usageNote(owner), protected...)
	if err != nil {
		if len(protected) != 0 {
			return Status{}, errors.New("cannot copy protected skill package")
		}
		return Status{}, err
	}
	declared, err := skillmetadata.Read(filepath.Join(rev, owner.Name), owner.Name)
	if err != nil {
		return Status{}, err
	}
	metadata.GuidanceVersion = GuidanceVersion
	metadata.Version = declared.Version
	metadata.Description = declared.Description
	if containsProtected([]byte(metadata.Version), protected) || containsProtected([]byte(metadata.Description), protected) ||
		containsProtected([]byte(metadata.SourceID), protected) || containsProtected([]byte(metadata.Revision), protected) ||
		containsProtected([]byte(metadata.ProviderVersion), protected) {
		return Status{}, errors.New("skill metadata contains a protected value")
	}
	if status.State == "current" && status.Package != nil && *status.Package == metadata && status.Digest == digest {
		return status, nil
	}
	m := manifest{1, owner, loc.dest, metadata, digest}
	data, err := json.Marshal(m)
	if err != nil {
		return Status{}, err
	}
	if err := os.WriteFile(filepath.Join(rev, "manifest.json"), data, 0600); err != nil {
		return Status{}, err
	}
	// Recheck before publishing in case a noncooperating writer changed the link.
	now, err := inspect(loc, owner)
	if err != nil {
		return Status{}, err
	}
	if now.State != status.State || now.Path != status.Path {
		return now, nil
	}
	target := filepath.Join(rev, owner.Name)
	if status.State == "missing" {
		if err := os.Symlink(target, loc.dest); err != nil {
			return Status{}, err
		}
	} else {
		temp := filepath.Join(filepath.Dir(loc.dest), ".wirecmd-link-"+id)
		if err := os.Symlink(target, temp); err != nil {
			return Status{}, err
		}
		defer os.Remove(temp)
		if err := os.Rename(temp, loc.dest); err != nil {
			return Status{}, err
		}
	}
	published = true
	return Status{State: "current", Package: &metadata, Digest: digest, Path: filepath.Join(target, "SKILL.md")}, nil
}

// Remove unlinks only a verified managed pointer and retains all revisions.
func Remove(base, relativeSkillsDir string, owner Owner) (Status, error) {
	loc, err := locate(base, relativeSkillsDir, owner)
	if err != nil {
		return Status{}, err
	}
	dir, err := directory(filepath.Dir(loc.dest), false)
	if errors.Is(err, fs.ErrNotExist) {
		return Status{State: "missing"}, nil
	}
	if err != nil {
		return Status{}, err
	}
	defer dir.Close()
	unlock, err := lock(dir, syscall.LOCK_EX)
	if err != nil {
		return Status{}, err
	}
	defer unlock()
	return removeVerified(loc, owner)
}

func removeVerified(loc location, owner Owner) (Status, error) {
	status, err := inspect(loc, owner)
	if err != nil || status.State != "current" {
		return status, err
	}
	if err := os.Remove(loc.dest); err != nil {
		return Status{}, err
	}
	return Status{State: "missing"}, nil
}

// RemoveNamed removes an orphaned association only when its manifest proves
// ownership for this scope, anchor, name and destination.
func RemoveNamed(base, relativeSkillsDir, scope, name string) (Status, error) {
	if reservedName(name) {
		return Status{State: "unmanaged"}, nil
	}
	loc, err := locate(base, relativeSkillsDir, Owner{Scope: scope, Anchor: base, Family: "_", Provider: "_", Name: name})
	if err != nil {
		return Status{}, err
	}
	dir, err := directory(filepath.Dir(loc.dest), false)
	if errors.Is(err, fs.ErrNotExist) {
		return Status{State: "missing"}, nil
	}
	if err != nil {
		return Status{}, err
	}
	defer dir.Close()
	unlock, err := lock(dir, syscall.LOCK_EX)
	if err != nil {
		return Status{}, err
	}
	defer unlock()
	link, err := os.Readlink(loc.dest)
	if errors.Is(err, fs.ErrNotExist) {
		return Status{State: "missing"}, nil
	}
	if err != nil {
		return Status{State: "unmanaged"}, nil
	}
	state, err := stateHome()
	if err != nil {
		return Status{}, err
	}
	root := filepath.Join(state, "wirecmd", "skill-packages-v1")
	rel, err := filepath.Rel(root, link)
	parts := strings.Split(rel, string(filepath.Separator))
	if err != nil || len(parts) != 3 || len(parts[0]) != 64 || !validID(parts[1]) || parts[2] != name || link != filepath.Join(root, parts[0], parts[1], name) {
		return Status{State: "unmanaged"}, nil
	}
	if _, err := hex.DecodeString(parts[0]); err != nil {
		return Status{State: "unmanaged"}, nil
	}
	rev := filepath.Dir(link)
	handle, err := directory(rev, false)
	if err != nil {
		return Status{State: "modified"}, nil
	}
	handle.Close()
	data, err := readRegular(filepath.Join(rev, "manifest.json"))
	if err != nil {
		return Status{State: "modified"}, nil
	}
	var m manifest
	if json.Unmarshal(data, &m) != nil || m.Format != 1 {
		return Status{State: "modified"}, nil
	}
	if m.Owner.Anchor != base || m.Owner.Scope != scope || m.Owner.Name != name || m.Destination != loc.dest {
		return Status{State: "unmanaged"}, nil
	}
	owned, err := locate(base, relativeSkillsDir, m.Owner)
	if err != nil || filepath.Join(owned.namespace, parts[1], name) != link {
		return Status{State: "unmanaged"}, nil
	}
	return removeVerified(owned, m.Owner)
}

func readRegular(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("not a regular file")
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil || !actual.Mode().IsRegular() || !os.SameFile(info, actual) {
		return nil, errors.New("file changed during inspection")
	}
	return io.ReadAll(f)
}

// tree hashes names, executable bits and contents in deterministic walk order.
// Package-internal symlinks and special files are deliberately unsupported.
func containsProtected(data []byte, protected []string) bool {
	for _, value := range protected {
		if value != "" && bytes.Contains(data, []byte(value)) {
			return true
		}
	}
	return false
}

func usageNote(owner Owner) string {
	// Escape arbitrary configured names and keep them as display text, not
	// interpolated shell arguments.
	provider := "`" + strings.ReplaceAll(strconv.QuoteToASCII(owner.Provider), "`", `\x60`) + "`"
	intro := "**Wirecmd usage.** This skill is associated with Wirecmd provider " + provider + ". "
	switch strings.ToLower(owner.Family) {
	case "mcp":
		return intro + "Use `wirecmd mcp SERVER` to list its tools and `wirecmd --help mcp SERVER tool TOOL` for the live schema and argument syntax. Replace `SERVER` and `TOOL` with the configured server and exact tool names."
	case "lsp":
		return intro + "Use `wirecmd lsp status` to inspect configured providers and `wirecmd --help lsp` for native operations and arguments."
	case "exec":
		return intro + "Use `wirecmd --help exec` for invocation syntax and `wirecmd exec NAME` with the configured profile name."
	default:
		return intro + "Use the main Wirecmd skill for invocation guidance."
	}
}

func tree(source, destination, note string, protected ...string) (string, error) {
	hash := sha256.New()
	err := filepath.WalkDir(source, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		if containsProtected([]byte(rel), protected) {
			return errors.New("skill path contains a protected value")
		}
		if entry.Name() == ".git" {
			return errors.New("package contains .git metadata")
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		var out string
		if destination != "" {
			out = filepath.Join(destination, rel)
		}
		if info.IsDir() {
			fmt.Fprintf(hash, "D%d:%s\n", len(rel), rel)
			if out != "" {
				return os.Mkdir(out, 0700)
			}
			return nil
		}
		if rel == "." || !info.Mode().IsRegular() {
			return errors.New("package contains a symlink or special file")
		}
		data, err := readRegular(path)
		if err != nil {
			return err
		}
		if containsProtected(data, protected) {
			return errors.New("skill file contains a protected value")
		}
		if rel == "SKILL.md" && note != "" {
			data, err = skillmetadata.WithBodyNote(data, note)
			if err != nil {
				return err
			}
			if containsProtected(data, protected) {
				return errors.New("skill file contains a protected value")
			}
		}
		executable := info.Mode().Perm()&0111 != 0
		sum := sha256.Sum256(data)
		fmt.Fprintf(hash, "F%d:%s:%t:%x\n", len(rel), rel, executable, sum)
		if out != "" {
			mode := os.FileMode(0600)
			if executable {
				mode = 0700
			}
			return os.WriteFile(out, data, mode)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}
