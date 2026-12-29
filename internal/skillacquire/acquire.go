// Package skillacquire obtains local or Git skill directories for publication.
package skillacquire

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"

	"github.com/Kaylebor/wirecmd/internal/config"
)

// Snapshot identifies the directory to publish. Cleanup releases temporary storage.
type Snapshot struct {
	Directory string
	Revision  string
	Cleanup   func()
}

// Acquire resolves a local directory or exports a Git commit without a checkout.
// References to already installed skills are handled by the caller.
func Acquire(ctx context.Context, source config.SkillSource) (Snapshot, error) {
	switch source.Kind {
	case config.SkillLocal:
		location, _, _, err := sourceDescriptor(source)
		if err != nil {
			return Snapshot{}, err
		}
		dir, err := filepath.EvalSymlinks(location)
		if err != nil {
			return Snapshot{}, errors.New("cannot resolve local skill directory")
		}
		dir, err = filepath.Abs(dir)
		if err != nil {
			return Snapshot{}, errors.New("cannot resolve local skill directory")
		}
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() {
			return Snapshot{}, errors.New("local skill source is not a directory")
		}
		return Snapshot{Directory: dir, Cleanup: func() {}}, nil
	case config.SkillGit:
		return acquireGit(ctx, source)
	default:
		return Snapshot{}, errors.New("unsupported skill acquisition kind")
	}
}

func localPath(location, file string) string {
	if filepath.IsAbs(location) {
		return location
	}
	return filepath.Join(filepath.Dir(file), location)
}

// SourceID identifies a configured source without contacting it. It excludes
// provenance except where that provenance resolves a relative location.
func SourceID(source config.SkillSource) (string, error) {
	if source.Kind == config.SkillCommand {
		if source.Command == nil || source.Path == "" {
			return "", errors.New("invalid command skill source")
		}
		// Identify only declared input. Never resolve a reference or include an
		// invocation's environment or its randomly assigned staging directory.
		value := func(v config.Value) any { return []any{v.Kind, v.Text} }
		args := make([]any, 0, len(source.Command.Args))
		for _, arg := range source.Command.Args {
			args = append(args, value(arg))
		}
		env := make(map[string]any, len(source.Command.Env))
		for _, entry := range source.Command.Env {
			env[entry.Name] = value(entry.Value)
		}
		data, err := json.Marshal([]any{source.Kind, value(source.Command.Command), args, env, source.Path})
		if err != nil {
			return "", errors.New("cannot identify skill source")
		}
		sum := sha256.Sum256(data)
		return hex.EncodeToString(sum[:]), nil
	}
	location, ref, subdir, err := sourceDescriptor(source)
	if err != nil {
		return "", err
	}
	data, err := json.Marshal(struct {
		Kind     config.SkillKind
		Location string
		Ref      string
		Path     string
	}{source.Kind, location, ref, subdir})
	if err != nil {
		return "", errors.New("cannot identify skill source")
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

func sourceDescriptor(source config.SkillSource) (location, ref, subdir string, err error) {
	switch source.Kind {
	case config.SkillLocal:
		if source.Location == "" || strings.ContainsRune(source.Location, 0) {
			return "", "", "", errors.New("invalid local skill source")
		}
		location, err = filepath.Abs(localPath(source.Location, source.File))
		if err != nil {
			return "", "", "", errors.New("cannot resolve local skill source")
		}
		return location, "", "", nil
	case config.SkillGit:
		location, err = gitLocation(source.Location, source.File)
		if err != nil {
			return "", "", "", err
		}
		// Local paths are resolved independently of the caller's working directory.
		if filepath.IsAbs(location) || !strings.Contains(location, ":") {
			location, err = filepath.Abs(location)
			if err != nil {
				return "", "", "", errors.New("cannot resolve Git skill source")
			}
		}
		subdir = source.Path
		if subdir == "" {
			subdir = "."
		}
		if subdir != "." && (!validTreePath(subdir) || path.Clean(subdir) != subdir) {
			return "", "", "", errors.New("Git skill path must be a clean relative directory")
		}
		ref = source.Ref
		if ref == "" {
			ref = "HEAD"
		}
		if !validRef(ref) {
			return "", "", "", errors.New("invalid Git skill ref")
		}
		return location, ref, subdir, nil
	default:
		return "", "", "", errors.New("unsupported skill acquisition kind")
	}
}

// Match Git's refname restrictions and disallow fetch refspec syntax.
func validRef(ref string) bool {
	if ref == "" || ref == "@" || strings.HasPrefix(ref, "-") ||
		strings.HasPrefix(ref, "/") || strings.HasSuffix(ref, "/") ||
		strings.HasSuffix(ref, ".") || strings.Contains(ref, "..") ||
		strings.Contains(ref, "@{") || strings.Contains(ref, "//") ||
		strings.ContainsAny(ref, "~^:?*[\\") {
		return false
	}
	for _, c := range ref {
		if c <= 0x20 || c == 0x7f || unicode.IsControl(c) {
			return false
		}
	}
	for _, part := range strings.Split(ref, "/") {
		if strings.HasPrefix(part, ".") || strings.HasSuffix(part, ".lock") {
			return false
		}
	}
	return true
}

var scpLocation = regexp.MustCompile(`^(?:[a-zA-Z0-9._-]+@)?[a-zA-Z0-9][a-zA-Z0-9._-]*:[^:]+$`)

func gitLocation(location, file string) (string, error) {
	if location == "" || strings.HasPrefix(location, "-") || strings.ContainsAny(location, "\x00\r\n") {
		return "", errors.New("invalid Git source location")
	}
	if strings.Contains(location, "://") {
		u, err := url.Parse(location)
		if err != nil || u.Host == "" && u.Scheme != "file" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
			return "", errors.New("invalid Git source URL")
		}
		switch u.Scheme {
		case "https":
			if u.User != nil {
				return "", errors.New("Git HTTPS URL must not contain credentials")
			}
		case "ssh":
			if u.User != nil {
				if _, hasPassword := u.User.Password(); hasPassword {
					return "", errors.New("Git SSH URL must not contain a password")
				}
			}
		case "file":
			if u.User != nil || (u.Host != "" && u.Host != "localhost") || !filepath.IsAbs(u.Path) {
				return "", errors.New("invalid Git file URL")
			}
		default:
			return "", errors.New("unsupported Git URL scheme")
		}
		return location, nil
	}
	if scpLocation.MatchString(location) {
		return location, nil
	}
	// Reject remote helpers and other colon-based transports.
	if strings.Contains(location, ":") {
		return "", errors.New("unsupported Git source transport")
	}
	return localPath(location, file), nil
}

func gitCommand(ctx context.Context, dir string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-c", "core.hooksPath=/dev/null"}, args...)...)
	cmd.Dir = dir
	// Do not inherit repository selection or object-directory overrides.
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		switch key {
		case "GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_ALLOW_PROTOCOL", "GIT_TERMINAL_PROMPT", "GIT_ASKPASS", "GIT_SSH_COMMAND", "GIT_SSH", "GIT_CONFIG_COUNT", "GIT_CONFIG_PARAMETERS", "GIT_CURL_VERBOSE":
			continue
		}
		if strings.HasPrefix(key, "GIT_CONFIG_KEY_") || strings.HasPrefix(key, "GIT_CONFIG_VALUE_") || strings.HasPrefix(key, "GIT_TRACE") {
			continue
		}
		cmd.Env = append(cmd.Env, entry)
	}
	cmd.Env = append(cmd.Env, "GIT_ALLOW_PROTOCOL=file:https:ssh", "GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS=/bin/false", "GIT_SSH_COMMAND=ssh -oBatchMode=yes")
	// Git errors may contain credential-bearing URLs. Never return raw stderr.
	cmd.Stderr = nil
	return cmd
}

func acquireGit(ctx context.Context, source config.SkillSource) (snap Snapshot, err error) {
	location, ref, subdir, err := sourceDescriptor(source)
	if err != nil {
		return Snapshot{}, err
	}
	temp, err := os.MkdirTemp("", "wirecmd-skill-")
	if err != nil {
		return Snapshot{}, errors.New("cannot create Git skill staging directory")
	}
	cleanup := func() { _ = os.RemoveAll(temp) }
	defer func() {
		if err != nil {
			cleanup()
		}
	}()
	// TMPDIR may be relative or have symlink ancestors, such as /var on macOS.
	// Publication requires a canonical source path.
	abs, err := filepath.Abs(temp)
	if err != nil {
		return Snapshot{}, errors.New("cannot resolve Git skill staging directory")
	}
	canonical, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return Snapshot{}, errors.New("cannot resolve Git skill staging directory")
	}
	temp = canonical
	repo := filepath.Join(temp, "repo")
	if err := gitCommand(ctx, temp, "init", "--bare", "--quiet", repo).Run(); err != nil {
		return Snapshot{}, errors.New("cannot initialize Git skill staging repository")
	}
	if err := gitCommand(ctx, repo, "fetch", "--quiet", "--no-tags", "--no-recurse-submodules", "--", location, ref).Run(); err != nil {
		return Snapshot{}, errors.New("cannot fetch Git skill ref; check source access and ref")
	}
	revision, err := gitCommand(ctx, repo, "rev-parse", "--verify", "FETCH_HEAD^{commit}").Output()
	if err != nil {
		return Snapshot{}, errors.New("Git skill ref does not resolve to a commit")
	}
	commit := strings.TrimSpace(string(revision))
	if !regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`).MatchString(commit) {
		return Snapshot{}, errors.New("invalid Git skill commit identity")
	}
	tree, err := gitCommand(ctx, repo, "ls-tree", "-r", "-z", "--full-tree", commit).Output()
	if err != nil {
		return Snapshot{}, errors.New("cannot inspect Git skill tree")
	}
	dir := filepath.Join(temp, "package")
	if err := os.Mkdir(dir, 0700); err != nil {
		return Snapshot{}, errors.New("cannot create Git skill package directory")
	}
	prefix := ""
	if subdir != "." {
		prefix = subdir + "/"
	}
	directories := map[string]bool{dir: true}
	count := 0
	for _, record := range bytes.Split(tree, []byte{0}) {
		if len(record) == 0 {
			continue
		}
		header, name, ok := strings.Cut(string(record), "\t")
		if !ok {
			return Snapshot{}, errors.New("invalid Git tree entry")
		}
		if !strings.HasPrefix(name, prefix) {
			continue
		}
		name = strings.TrimPrefix(name, prefix)
		if !validTreePath(name) {
			return Snapshot{}, errors.New("unsafe path in Git skill tree")
		}
		fields := strings.Fields(header)
		if len(fields) != 3 || fields[1] != "blob" || (fields[0] != "100644" && fields[0] != "100755") {
			return Snapshot{}, errors.New("Git skill contains unsupported symlink or submodule; use regular files")
		}
		data, err := gitCommand(ctx, repo, "cat-file", "blob", fields[2]).Output()
		if err != nil {
			return Snapshot{}, errors.New("cannot read Git skill file")
		}
		if bytes.HasPrefix(data, []byte("version https://git-lfs.github.com/spec/v1")) {
			return Snapshot{}, errors.New("Git skill contains a Git LFS pointer; provide files as ordinary Git blobs")
		}
		target := filepath.Join(dir, filepath.FromSlash(name))
		var parents []string
		for parent := filepath.Dir(target); !directories[parent]; parent = filepath.Dir(parent) {
			parents = append(parents, parent)
		}
		for i := len(parents) - 1; i >= 0; i-- {
			if err := os.Mkdir(parents[i], 0700); err != nil {
				return Snapshot{}, errors.New("cannot create Git skill directory; check for conflicting paths")
			}
			directories[parents[i]] = true
		}
		mode := os.FileMode(0600)
		if fields[0] == "100755" {
			mode = 0700
		}
		file, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
		if err != nil {
			return Snapshot{}, errors.New("cannot create Git skill file; check for conflicting paths")
		}
		_, writeErr := file.Write(data)
		closeErr := file.Close()
		if writeErr != nil || closeErr != nil {
			return Snapshot{}, errors.New("cannot write Git skill file")
		}
		count++
	}
	if count == 0 {
		return Snapshot{}, errors.New("Git skill directory is missing or empty")
	}
	return Snapshot{Directory: dir, Revision: commit, Cleanup: cleanup}, nil
}

func validTreePath(name string) bool {
	if name == "" || strings.ContainsAny(name, "\\:\x00") || strings.HasPrefix(name, "/") {
		return false
	}
	for _, part := range strings.Split(name, "/") {
		if part == "" || part == "." || part == ".." || strings.EqualFold(part, ".git") {
			return false
		}
	}
	return true
}
