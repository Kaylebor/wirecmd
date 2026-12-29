package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/Kaylebor/wirecmd/internal/buildinfo"
	"github.com/Kaylebor/wirecmd/internal/config"
	"github.com/Kaylebor/wirecmd/internal/discovery"
	"github.com/Kaylebor/wirecmd/internal/skillinstall"
	"github.com/Kaylebor/wirecmd/internal/skillpackages"
	"github.com/Kaylebor/wirecmd/skills"
)

const skillWatchInterval = 2 * time.Second
const skillFullReconcileInterval = 30 * time.Second

func skillRegistration(scope, base, directory string, source configContext) (skillinstall.Registration, error) {
	global, err := discovery.GlobalConfigPath()
	if err != nil {
		return skillinstall.Registration{}, err
	}
	global, err = filepath.Abs(global)
	if err != nil {
		return skillinstall.Registration{}, err
	}
	return skillinstall.Registration{Scope: scope, Base: base, Directory: directory, GlobalConfig: global, TrustedBoundary: source.TrustedBoundary}, nil
}

func skillRegistrationError() *appError {
	return configurationError("skill_registration_failed", "cannot access private skill registration state", "check the Wirecmd state directory and retry")
}

func registrationTarget(r skillinstall.Registration) string {
	name := "wirecmd"
	if r.Scope == "project" {
		name = "wirecmd-project"
	}
	return filepath.Join(r.Directory, name)
}

func registrationMatchesEnvironment(r skillinstall.Registration) bool {
	expected, err := skillRegistration(r.Scope, r.Base, r.Directory, configContext{})
	if err != nil || expected.GlobalConfig != r.GlobalConfig {
		return false
	}
	if r.Scope == "global" {
		home, err := skillBase("global")
		return err == nil && home == r.Base
	}
	return true
}

func registeredTarget(r skillinstall.Registration) (skillinstall.Registration, bool, error) {
	records, err := skillinstall.Registrations()
	if err != nil {
		return r, false, err
	}
	for _, current := range records {
		if current.Scope == r.Scope && current.Base == r.Base && current.Directory == r.Directory {
			return current, true, nil
		}
	}
	return r, false, nil
}

// recordSkillTarget is called with the target lock held. Preserve an older
// trusted boundary until its owned publications have been withdrawn.
func recordSkillTarget(r skillinstall.Registration) *appError {
	current, found, err := registeredTarget(r)
	if err != nil {
		return skillRegistrationError()
	}
	if found && current.Scope == "project" {
		revoked, err := registeredTrustRevoked(current)
		if err != nil {
			return skillRegistrationError()
		}
		if revoked {
			if err := withdrawRegistration(current); err != nil {
				return userActionError("skill_withdrawal_failed", "cannot withdraw revoked project skill publications", "inspect affected project skill directories")
			}
			return userActionError("workspace_untrusted", "project skill installation lost workspace trust", "trust the workspace before installing its skills")
		}
		if r.TrustedBoundary == "" {
			r.TrustedBoundary = current.TrustedBoundary
		}
	}
	if err := skillinstall.Register(r); err != nil {
		return skillRegistrationError()
	}
	if appErr := checkSkillRegistrationTrust(r); appErr != nil {
		if appErr.code == "workspace_untrusted" {
			if err := withdrawRegistration(r); err != nil {
				return userActionError("skill_withdrawal_failed", "cannot withdraw revoked project skill publications", "inspect affected project skill directories")
			}
		} else if err := restoreSkillRegistration(r, current, found); err != nil {
			return skillRegistrationError()
		}
		return appErr
	}
	return nil
}

func restoreSkillRegistration(target, previous skillinstall.Registration, found bool) error {
	if found {
		return skillinstall.Register(previous)
	}
	return skillinstall.ForgetRegistration(target)
}

// trust is checked again after recording the target and before publishing. A
// concurrent untrust either sees the registration and waits for its lock, or
// this check sees the revocation and prevents publication.
func checkSkillRegistrationTrust(r skillinstall.Registration) *appError {
	if r.Scope != "project" {
		return nil
	}
	_, trusted, _, err := discovery.Status(r.Base)
	if err != nil {
		return configurationError("skill_trust_check_failed", "cannot verify project skill trust", "check the workspace trust state")
	}
	if r.TrustedBoundary != "" && !trusted {
		return userActionError("workspace_untrusted", "project skill installation lost workspace trust", "trust the workspace before installing its skills")
	}
	if _, err := discovery.Resolve(r.Base); err != nil {
		var untrusted *discovery.UntrustedError
		var missing *discovery.NotFoundError
		if errors.As(err, &untrusted) {
			return userActionError("workspace_untrusted", "project skill installation is untrusted", "trust the workspace before installing its skills")
		}
		if !errors.As(err, &missing) {
			return configurationError("skill_trust_check_failed", "cannot verify project skill trust", "check the workspace trust state")
		}
	}
	return nil
}

// withdrawRegistration removes only intact owned publications in this target.
// A modified owned package is reported for manual action; unrelated entries
// and retained package revisions are left alone.
func withdrawRegistration(r skillinstall.Registration) error {
	var failures []error
	state, err := skillinstall.Remove(r.Base, registrationTarget(r))
	if err != nil || state == "modified" {
		failures = append(failures, errors.New("cannot withdraw the managed generated skill"))
	}
	entries, err := os.ReadDir(filepath.Join(r.Base, r.Directory))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		failures = append(failures, errors.New("cannot inspect associated skill publications"))
	}
	for _, entry := range entries {
		if entry.Type()&os.ModeSymlink == 0 || !config.ValidSkillName(entry.Name()) || reservedSkillName(entry.Name()) {
			continue
		}
		status, err := skillpackages.RemoveNamed(r.Base, r.Directory, r.Scope, entry.Name())
		if err != nil || status.State == "modified" {
			failures = append(failures, errors.New("cannot withdraw a managed associated skill"))
		}
	}
	if len(failures) != 0 {
		return errors.Join(failures...)
	}
	return skillinstall.ForgetRegistration(r)
}

func registeredTrustRevoked(r skillinstall.Registration) (bool, error) {
	if r.Scope != "project" {
		return false, nil
	}
	_, trusted, _, err := discovery.Status(r.Base)
	if errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	if err != nil {
		return false, err
	}
	if r.TrustedBoundary != "" && !trusted {
		return true, nil
	}
	if _, err := discovery.Resolve(r.Base); err != nil {
		var untrusted *discovery.UntrustedError
		if errors.As(err, &untrusted) {
			return true, nil
		}
		var missing *discovery.NotFoundError
		if !errors.As(err, &missing) {
			return false, err
		}
	}
	return false, nil
}

// withdrawRevokedSkills applies trust revocation even when the daemon is down.
func withdrawRevokedSkills(workspace string) error {
	records, err := skillinstall.Registrations()
	if err != nil {
		return err
	}
	var failures []error
	for _, r := range records {
		if r.Scope != "project" || !pathContains(workspace, r.Base) {
			continue
		}
		unlock, err := skillinstall.LockRegistration(r, false)
		if err != nil {
			failures = append(failures, err)
			continue
		}
		current, found, err := registeredTarget(r)
		if err == nil && found {
			// The former trusted root may have been replaced by another trusted root.
			revoked, checkErr := registeredTrustRevoked(current)
			if errors.Is(checkErr, fs.ErrNotExist) {
				err = skillinstall.ForgetRegistration(current)
			} else if checkErr != nil {
				err = checkErr
			} else if revoked {
				err = withdrawRegistration(current)
			}
		}
		unlock()
		if err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

type skillFileStamp struct {
	info   os.FileInfo
	failed bool
}

func observeSkillPaths(paths []string, cache map[string]skillFileStamp) map[string]skillFileStamp {
	result := make(map[string]skillFileStamp, len(paths))
	for _, path := range paths {
		if path == "" {
			continue
		}
		stamp, ok := cache[path]
		if !ok {
			info, err := os.Lstat(path)
			stamp = skillFileStamp{info: info, failed: err != nil && !errors.Is(err, fs.ErrNotExist)}
			if cache != nil {
				cache[path] = stamp
			}
		}
		result[path] = stamp
	}
	return result
}
func sameSkillStamps(a, b map[string]skillFileStamp) bool {
	if len(a) != len(b) {
		return false
	}
	for path, x := range a {
		y, ok := b[path]
		if !ok || x.failed != y.failed || (x.info == nil) != (y.info == nil) {
			return false
		}
		if x.info != nil && (!os.SameFile(x.info, y.info) || x.info.ModTime() != y.info.ModTime() || x.info.Size() != y.info.Size() || x.info.Mode() != y.info.Mode()) {
			return false
		}
	}
	return true
}
func registrationWatchPaths(r skillinstall.Registration) []string {
	state := daemonStateRoot()
	paths := []string{r.GlobalConfig, filepath.Join(r.Base, r.Directory), filepath.Join(r.Base, registrationTarget(r), "SKILL.md"), filepath.Join(state, "trust.json"), filepath.Join(state, "observations-v1", "state.json")}
	if r.Scope == "project" {
		for dir := r.Base; ; dir = filepath.Dir(dir) {
			paths = append(paths, filepath.Join(dir, ".wirecmd", "config.kdl"))
			if filepath.Dir(dir) == dir {
				break
			}
		}
	}
	return paths
}

type skillWatchState struct {
	paths   []string
	stamps  map[string]skillFileStamp
	checked time.Time
	failed  bool
}

// Reconcile only registered targets and only existing owned generated files.
// Changed configuration is inspected offline; installers and providers are never started.
func reconcileRegisteredSkill(ctx context.Context, r skillinstall.Registration, d *daemon) ([]string, error) {
	paths := registrationWatchPaths(r)
	if !registrationMatchesEnvironment(r) {
		return paths, nil
	}
	unlock, locked, err := skillinstall.TryLockRegistration(r)
	if err != nil {
		return paths, err
	}
	if !locked {
		return nil, nil
	}
	defer unlock()
	current, found, err := registeredTarget(r)
	if err != nil || !found {
		return paths, err
	}
	r = current
	if !registrationMatchesEnvironment(r) {
		return paths, nil
	}
	if canonical, err := canonicalDirectory(r.Base); err != nil || canonical != r.Base {
		if errors.Is(err, fs.ErrNotExist) {
			return paths, skillinstall.ForgetRegistration(r)
		}
		return paths, errors.New("registered skill anchor is unavailable")
	}
	revoked, err := registeredTrustRevoked(r)
	if err != nil {
		return paths, err
	}
	if revoked {
		if d != nil {
			d.revokeDiscoveredConfig(r.Base)
		}
		return paths, withdrawRegistration(r)
	}
	source, loaded, appErr := skillConfiguration(r.Scope, r.Base)
	if appErr != nil {
		return paths, errors.New("cannot load registered skill configuration")
	}
	paths = append(paths, source.Configs...)
	var reconciliationErr error
	if d != nil && r.Scope == "project" {
		if appErr := d.reconcileDiscoveredConfig(ctx, source, loaded); appErr != nil {
			return paths, errors.New("cannot reconcile registered daemon configuration")
		}
	} else if d != nil {
		if appErr := d.reconcileGlobalConfig(ctx); appErr != nil {
			// A separate invalid project must not block global guidance.
			reconciliationErr = errors.New("cannot reconcile one or more daemon configurations")
		}
	}
	records, _, appErr := readSkillInventory(r.Scope, source, loaded)
	if appErr != nil {
		return paths, errors.New("cannot read registered skill inventory")
	}
	associations := associatedSkills(r.Scope, r.Base, loaded.Config, records)
	statuses := inspectAssociatedSkills(r.Base, r.Directory, associations)
	for i, a := range associations {
		paths = append(paths, filepath.Join(r.Base, r.Directory, a.owner.Name))
		if p := statuses[i].Path; p != "" {
			paths = append(paths, p)
		}
		if a.definition.Source.Kind == config.SkillReference {
			p := a.definition.Source.Location
			if !filepath.IsAbs(p) {
				p = filepath.Join(filepath.Dir(a.definition.Source.File), p)
			}
			paths = append(paths, filepath.Join(p, "SKILL.md"))
		}
	}
	name, project := "wirecmd", ""
	if r.Scope == "project" {
		name, project = "wirecmd-project", r.Base
	}
	content := skills.Render(loaded.Config, name, buildinfo.Version(), buildinfo.DocumentationRef(), project, records, associationGuidance(statuses))
	if appErr := checkSkillRegistrationTrust(r); appErr != nil {
		return paths, errors.New("registered skill trust changed during reconciliation")
	}
	state, err := skillinstall.Publish(r.Base, registrationTarget(r), content, true)
	if err != nil {
		return paths, err
	}
	if state == "modified" || state == "unmanaged" {
		return paths, errors.New("registered skill has been modified or replaced")
	}
	// Keep the registration even for a missing generated skill: project links
	// can have been installed independently and remain subject to revocation.
	if source.TrustedBoundary != "" {
		r.TrustedBoundary = source.TrustedBoundary
	}
	return paths, errors.Join(skillinstall.Register(r), reconciliationErr)
}

// Explicit inventory and package operations can update their registered
// guidance immediately, including when no daemon is running. The daemon
// retries busy targets on its next change-detection pass.
func reconcileRegisteredScope(ctx context.Context, scope, base, directory string, errOut io.Writer) {
	if ctx.Err() != nil {
		return
	}
	records, err := skillinstall.Registrations()
	if err != nil {
		fmt.Fprintln(errOut, "wirecmd warning: cannot read managed skill registrations")
		return
	}
	for _, r := range records {
		if r.Scope != scope || r.Base != base || (directory != "" && r.Directory != directory) {
			continue
		}
		updated, err := reconcileRegisteredSkill(ctx, r, nil)
		if err != nil {
			fmt.Fprintln(errOut, "wirecmd warning: could not regenerate a registered skill; inspect its status")
		} else if updated == nil {
			fmt.Fprintln(errOut, "wirecmd warning: registered skill is busy; regenerate if the daemon is unavailable")
		}
	}
}

func (d *daemon) watchManagedSkills() {
	ticker := time.NewTicker(skillWatchInterval)
	defer ticker.Stop()
	watched := map[skillinstall.Registration]skillWatchState{}
	registryFailed := false
	var trustStamps map[string]skillFileStamp
	var trustRetry time.Time
	for {
		if d.ctx.Err() != nil {
			return
		}
		// Trust changes are independent of registration lifetime: a CLI
		// untrust may already have withdrawn and removed a registration.
		cycleStamps := map[string]skillFileStamp{}
		currentTrust := observeSkillPaths([]string{filepath.Join(daemonStateRoot(), "trust.json")}, cycleStamps)
		if trustStamps == nil || !sameSkillStamps(trustStamps, currentTrust) || (!trustRetry.IsZero() && !time.Now().Before(trustRetry)) {
			if appErr := d.reconcileGlobalConfig(d.ctx); appErr != nil {
				if trustRetry.IsZero() {
					fmt.Fprintln(d.stderr, "wirecmd warning: could not reconcile all daemon contexts after trust change")
				}
				trustRetry = time.Now().Add(skillFullReconcileInterval)
			} else {
				trustRetry = time.Time{}
			}
			trustStamps = currentTrust
		}
		records, err := skillinstall.Registrations()
		if err != nil {
			if !registryFailed {
				fmt.Fprintln(d.stderr, "wirecmd warning: cannot read managed skill registrations")
			}
			registryFailed = true
		} else {
			registryFailed = false
			next := make(map[skillinstall.Registration]skillWatchState, len(records))
			for _, r := range records {
				if d.ctx.Err() != nil {
					return
				}
				previous, ok := watched[r]
				now := time.Now()
				paths := previous.paths
				if len(paths) == 0 {
					paths = registrationWatchPaths(r)
				}
				stamps := observeSkillPaths(paths, cycleStamps)
				if ok && now.Sub(previous.checked) < skillFullReconcileInterval && sameSkillStamps(previous.stamps, stamps) {
					next[r] = previous
					continue
				}
				updated, err := reconcileRegisteredSkill(d.ctx, r, d)
				if updated == nil {
					next[r] = previous
					continue
				}
				if err != nil && !previous.failed {
					fmt.Fprintln(d.stderr, "wirecmd warning: a registered skill could not be reconciled; inspect its status")
				}
				// Preserve pre-work stamps for known inputs to catch concurrent edits
				// (including the publication itself) on the next tick.
				checked := observeSkillPaths(updated, nil)
				for path, stamp := range stamps {
					if _, exists := checked[path]; exists {
						checked[path] = stamp
					}
				}
				next[r] = skillWatchState{paths: updated, stamps: checked, checked: now, failed: err != nil}
			}
			watched = next
		}
		select {
		case <-d.ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
