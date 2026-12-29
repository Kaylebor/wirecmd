// Package skillinstall publishes a single managed skill file beneath a project.
package skillinstall

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

const marker = "\n<!-- wirecmd-managed-skill:v1 anchor="
const separator = " sha256="
const ending = " -->\n"

func document(content []byte, anchor string) []byte {
	sum := sha256.Sum256(content)
	result := append([]byte(nil), content...)
	return append(result, []byte(marker+anchor+separator+hex.EncodeToString(sum[:])+ending)...)
}

// Inspect reports missing, current, stale, modified, or unmanaged without writing.
func Inspect(base, relativeDir string, content []byte) (string, error) {
	root, err := open(base, relativeDir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	dir, err := targetRoot(root, relativeDir, false)
	if errors.Is(err, fs.ErrNotExist) {
		return "missing", nil
	}
	if err != nil {
		return "", err
	}
	defer dir.Close()
	unlock, err := lockDirectory(dir, syscall.LOCK_SH)
	if err != nil {
		return "", err
	}
	defer unlock()
	state, _, err := inspect(dir, content, anchorID(base), "")
	return state, err
}

// Publish installs a missing skill or regenerates an intact managed skill.
// Refusals return the observed state without modifying the skill.
func Publish(base, relativeDir string, content []byte, regenerate bool) (string, error) {
	root, err := open(base, relativeDir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	dir, err := targetRoot(root, relativeDir, !regenerate)
	if errors.Is(err, fs.ErrNotExist) && regenerate {
		return "missing", nil
	}
	if err != nil {
		return "", err
	}
	defer dir.Close()
	unlock, err := lockDirectory(dir, syscall.LOCK_EX)
	if err != nil {
		return "", err
	}
	defer unlock()
	anchor := anchorID(base)
	state, previous, err := inspect(dir, content, anchor, "")
	if err != nil {
		return "", err
	}
	if state == "current" {
		return state, nil
	}
	if (regenerate && state != "stale") || (!regenerate && state != "missing") {
		return state, nil
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return "", err
	}
	temp := ".wirecmd-skill-" + hex.EncodeToString(nonce[:])
	file, err := dir.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return "", err
	}
	defer dir.Remove(temp)
	_, writeErr := file.Write(document(content, anchor))
	closeErr := file.Close()
	if writeErr != nil {
		return "", writeErr
	}
	if closeErr != nil {
		return "", closeErr
	}
	// External editors do not take our lock. Recheck before replacing a file.
	now, current, err := inspect(dir, content, anchor, temp)
	if err != nil {
		return "", err
	}
	if now != state || !bytes.Equal(previous, current) {
		return now, nil
	}
	if state == "missing" {
		if err := dir.Link(temp, "SKILL.md"); err != nil {
			if errors.Is(err, fs.ErrExist) {
				state, _, err := inspect(dir, content, anchor, temp)
				return state, err
			}
			return "", err
		}
	} else if err := dir.Rename(temp, "SKILL.md"); err != nil {
		return "", err
	}
	return "current", nil
}

func anchorID(base string) string {
	sum := sha256.Sum256([]byte(base))
	return hex.EncodeToString(sum[:])
}

// Lock the target inode so overlapping project anchors share the same lock.
func lockDirectory(dir *os.Root, mode int) (func(), error) {
	file, err := dir.Open(".")
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(file.Fd()), mode); err != nil {
		file.Close()
		return nil, err
	}
	return func() {
		_ = syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
		_ = file.Close()
	}, nil
}

func open(base, relativeDir string) (*os.Root, error) {
	if !filepath.IsAbs(base) || filepath.Clean(base) != base {
		return nil, errors.New("base must be a canonical absolute directory")
	}
	canonical, err := filepath.EvalSymlinks(base)
	if err != nil {
		return nil, err
	}
	if canonical != base {
		return nil, errors.New("base must be a canonical absolute directory")
	}
	if !filepath.IsLocal(relativeDir) || relativeDir == "." || filepath.Clean(relativeDir) != relativeDir {
		return nil, errors.New("skill directory must be a clean relative path")
	}
	return os.OpenRoot(base)
}

// Check components before opening the target. Root confines operations to base.
func targetRoot(root *os.Root, dir string, create bool) (*os.Root, error) {
	current := root
	for _, part := range strings.Split(dir, string(filepath.Separator)) {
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
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			if current != root {
				current.Close()
			}
			return nil, fmt.Errorf("skill directory component is not a real directory: %s", part)
		}
		next, err := current.OpenRoot(part)
		if current != root {
			current.Close()
		}
		if err != nil {
			return nil, err
		}
		// Check the opened directory against the entry we inspected.
		file, err := next.Open(".")
		if err != nil {
			next.Close()
			return nil, err
		}
		actual, err := file.Stat()
		file.Close()
		if err != nil || !os.SameFile(info, actual) {
			next.Close()
			return nil, errors.New("skill directory changed during inspection")
		}
		current = next
	}
	return current, nil
}

func inspect(dir *os.Root, content []byte, anchor, ownedTemp string) (string, []byte, error) {
	info, err := dir.Lstat("SKILL.md")
	if errors.Is(err, fs.ErrNotExist) {
		entries, err := fs.ReadDir(dir.FS(), ".")
		if err != nil {
			return "", nil, err
		}
		for _, entry := range entries {
			if entry.Name() != ownedTemp {
				return "unmanaged", nil, nil
			}
		}
		return "missing", nil, nil
	}
	if err != nil {
		return "", nil, err
	}
	if !info.Mode().IsRegular() {
		return "", nil, errors.New("SKILL.md is not a regular file")
	}
	// Nonblocking and no-follow prevent a swapped FIFO or symlink from blocking
	// or redirecting the read after Lstat.
	file, err := dir.OpenFile("SKILL.md", os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return "", nil, err
	}
	defer file.Close()
	actual, err := file.Stat()
	if err != nil {
		return "", nil, err
	}
	if !actual.Mode().IsRegular() || !os.SameFile(info, actual) {
		return "", nil, errors.New("SKILL.md changed during inspection")
	}
	data, err := io.ReadAll(file)
	if err != nil {
		return "", nil, err
	}
	idx := bytes.LastIndex(data, []byte(marker))
	if idx < 0 {
		return "unmanaged", data, nil
	}
	tail := data[idx+len(marker):]
	if len(tail) != 64+len(separator)+64+len(ending) ||
		string(tail[:64]) != anchor || !bytes.HasPrefix(tail[64:], []byte(separator)) || !bytes.HasSuffix(tail, []byte(ending)) {
		return "unmanaged", data, nil
	}
	digest, err := hex.DecodeString(string(tail[64+len(separator) : 64+len(separator)+64]))
	if err != nil {
		return "unmanaged", data, nil
	}
	sum := sha256.Sum256(data[:idx])
	if !bytes.Equal(digest, sum[:]) {
		return "modified", data, nil
	}
	if bytes.Equal(data[:idx], content) {
		return "current", data, nil
	}
	return "stale", data, nil
}

// Remove unlinks only an intact managed file for this anchor. Modified and
// unmanaged installations remain untouched.
func Remove(base, relativeDir string) (string, error) {
	root, err := open(base, relativeDir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	dir, err := targetRoot(root, relativeDir, false)
	if errors.Is(err, fs.ErrNotExist) {
		return "missing", nil
	}
	if err != nil {
		return "", err
	}
	defer dir.Close()
	unlock, err := lockDirectory(dir, syscall.LOCK_EX)
	if err != nil {
		return "", err
	}
	defer unlock()
	state, _, err := inspect(dir, nil, anchorID(base), "")
	if err != nil {
		return "", err
	}
	if state != "current" && state != "stale" {
		return state, nil
	}
	if err := dir.Remove("SKILL.md"); err != nil {
		return "", err
	}
	return "missing", nil
}
