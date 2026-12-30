package cli

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/Kaylebor/wirecmd/internal/config"
	"github.com/Kaylebor/wirecmd/internal/observations"
	"github.com/Kaylebor/wirecmd/internal/skillacquire"
	"github.com/Kaylebor/wirecmd/internal/skillinstall"
	"github.com/Kaylebor/wirecmd/internal/skillmetadata"
	"github.com/Kaylebor/wirecmd/internal/skillpackages"
	"github.com/Kaylebor/wirecmd/skills"
)

type associatedSkill struct {
	owner           skillpackages.Owner
	definition      *config.Skill
	reportedVersion string
	collision       bool
}

type associatedSkillStatus struct {
	Family                   string           `json:"family"`
	Provider                 string           `json:"provider"`
	Name                     string           `json:"name"`
	SourceKind               config.SkillKind `json:"source_kind"`
	Status                   string           `json:"status"`
	Compatibility            string           `json:"compatibility"`
	InstalledCompatibility   string           `json:"installed_compatibility,omitempty"`
	InstalledRequiredVersion string           `json:"installed_required_provider_version,omitempty"`
	DesiredRef               string           `json:"desired_ref,omitempty"`
	RequiredVersion          string           `json:"required_provider_version,omitempty"`
	ObservedVersion          string           `json:"observed_provider_version,omitempty"`
	Version                  string           `json:"version,omitempty"`
	Revision                 string           `json:"revision,omitempty"`
	Digest                   string           `json:"digest,omitempty"`
	Path                     string           `json:"path,omitempty"`
	Error                    *errorBody       `json:"error,omitempty"`
}

func associatedSkills(scope, base string, cfg *config.Config, observed map[string]observations.Record) []associatedSkill {
	var result []associatedSkill
	counts := map[string]int{}
	add := func(family, provider, version string, definitions map[string]*config.Skill) {
		for name, definition := range definitions {
			counts[name]++
			result = append(result, associatedSkill{owner: skillpackages.Owner{Scope: scope, Anchor: base, Family: family, Provider: provider, Name: name}, definition: definition, reportedVersion: version})
		}
	}
	for _, server := range cfg.Servers {
		version := ""
		if catalog := observed[server.Name].Catalog; catalog != nil {
			version = catalog.ServerVersion
		}
		add("MCP", server.Name, version, server.Skills)
	}
	for _, server := range cfg.LSPs {
		add("LSP", server.Name, "", server.Skills)
	}
	for _, command := range cfg.Execs {
		add("exec", command.Name, "", command.Skills)
	}
	for i := range result {
		r := &result[i]
		r.collision = counts[r.owner.Name] > 1 || reservedSkillName(r.owner.Name)
	}
	sort.Slice(result, func(i, j int) bool {
		a, b := result[i].owner, result[j].owner
		if a.Family != b.Family {
			return a.Family < b.Family
		}
		if a.Provider != b.Provider {
			return a.Provider < b.Provider
		}
		return a.Name < b.Name
	})
	return result
}

func reservedSkillName(name string) bool { return name == "wirecmd" || name == "wirecmd-project" }

func (a associatedSkill) status() associatedSkillStatus {
	s := associatedSkillStatus{Family: a.owner.Family, Provider: a.owner.Provider, Name: a.owner.Name, SourceKind: a.definition.Source.Kind, ObservedVersion: a.reportedVersion, Compatibility: "unverified"}
	if v := a.definition.ProviderVersion; v != nil {
		s.RequiredVersion = v.Text
	}
	s.Compatibility = versionCompatibility(s.RequiredVersion, s.ObservedVersion)
	if a.definition.Source.Kind == config.SkillGit {
		s.DesiredRef = a.definition.Source.Ref
		if s.DesiredRef == "" {
			s.DesiredRef = "HEAD"
		}
	}
	return s
}

func versionCompatibility(required, observed string) string {
	if required == "" || observed == "" {
		return "unverified"
	}
	if required == observed {
		return "observed-match"
	}
	return "mismatch"
}

func referenceSkill(source config.SkillSource, name string) (string, skillmetadata.Metadata, error) {
	location := source.Location
	if !filepath.IsAbs(location) {
		location = filepath.Join(filepath.Dir(source.File), location)
	}
	resolved, err := filepath.EvalSymlinks(location)
	if err != nil {
		return "", skillmetadata.Metadata{}, err
	}
	resolved, err = filepath.Abs(resolved)
	if err != nil {
		return "", skillmetadata.Metadata{}, err
	}
	metadata, err := skillmetadata.Read(resolved, name)
	return filepath.Join(resolved, "SKILL.md"), metadata, err
}

func inspectAssociatedSkill(base, dir string, a associatedSkill) (associatedSkillStatus, *appError) {
	s := a.status()
	if a.collision {
		s.Status = "collision"
		return s, configurationError("skill_name_collision", "associated skill name is ambiguous or reserved", "choose a distinct skill name")
	}
	source := *a.definition.Source
	if source.Kind == config.SkillReference {
		path, metadata, err := referenceSkill(source, s.Name)
		if err != nil {
			s.Status = "unavailable"
			return s, configurationError("skill_reference_unavailable", "cannot read referenced skill", "check the configured reference and SKILL.md")
		}
		s.Status, s.Version, s.Path = "reference", metadata.Version, path
		return s, nil
	}
	sourceID, err := skillacquire.SourceID(source)
	if err != nil {
		s.Status = "invalid"
		return s, configurationError("skill_source_invalid", err.Error(), "correct the configured skill source")
	}
	installed, err := skillpackages.Inspect(base, dir, a.owner)
	if err != nil {
		s.Status = "unavailable"
		return s, configurationError("skill_inspection_failed", "cannot inspect managed skill package", "check installation directory and private state")
	}
	s.Status = installed.State
	if p := installed.Package; p != nil {
		s.InstalledRequiredVersion = p.ProviderVersion
		s.InstalledCompatibility = versionCompatibility(p.ProviderVersion, s.ObservedVersion)
		s.Version, s.Revision, s.Digest, s.Path = p.Version, p.Revision, installed.Digest, installed.Path
		if s.Revision == "" {
			s.Revision = s.Digest
		}
		if p.SourceID != sourceID || p.ProviderVersion != s.RequiredVersion || p.GuidanceVersion != skillpackages.GuidanceVersion {
			s.Status = "stale"
			s.Path = ""
		}
	}
	return s, nil
}

func inspectAssociatedSkills(base, dir string, associations []associatedSkill) []associatedSkillStatus {
	statuses := make([]associatedSkillStatus, 0, len(associations))
	for _, a := range associations {
		s, err := inspectAssociatedSkill(base, dir, a)
		if err != nil {
			s.Error = bodyFromAppError(err)
		}
		statuses = append(statuses, s)
	}
	return statuses
}

func associationGuidance(statuses []associatedSkillStatus) []skills.AssociatedSkill {
	result := make([]skills.AssociatedSkill, 0, len(statuses))
	for _, s := range statuses {
		compatibility := s.Compatibility
		if s.InstalledCompatibility != "" {
			compatibility = s.InstalledCompatibility
		}
		result = append(result, skills.AssociatedSkill{Family: s.Family, Provider: s.Provider, Name: s.Name, Status: s.Status, Compatibility: compatibility, Path: s.Path})
	}
	return result
}

func syncOneAssociatedSkill(ctx context.Context, base, dir string, a associatedSkill, configSource configContext, loaded *loadedConfiguration, errOut io.Writer) (result associatedSkillStatus, resultErr *appError) {
	s, appErr := inspectAssociatedSkill(base, dir, a)
	if appErr != nil {
		return s, appErr
	}
	if s.Compatibility == "mismatch" {
		return s, userActionError("skill_version_mismatch", "configured provider version differs from the last observed provider version", "select a compatible skill and provider version")
	}
	if s.Status == "reference" {
		return s, nil
	}
	if s.Status != "missing" && s.Status != "current" && s.Status != "stale" {
		return s, userActionError("skill_"+s.Status, "cannot replace existing skill package", "resolve the existing destination manually")
	}
	source := *a.definition.Source
	// A full commit ID is immutable. A branch, tag or HEAD is refreshed explicitly.
	if s.Status == "current" && source.Kind == config.SkillGit && (len(source.Ref) == 40 || len(source.Ref) == 64) && strings.EqualFold(source.Ref, s.Revision) {
		finish, err := lockProjectSkillPublication(a.owner.Scope, base, dir, configSource)
		if err != nil {
			return s, err
		}
		if finish(true) != nil {
			return s, skillRegistrationError()
		}
		return s, nil
	}
	sourceID, err := skillacquire.SourceID(source)
	if err != nil {
		return s, configurationError("skill_source_invalid", err.Error(), "correct the configured skill source")
	}
	var directory, revision string
	var protected []string
	if source.Kind == config.SkillCommand {
		fmt.Fprintln(errOut, "wirecmd warning: installer uses staged directories without filesystem confinement")
		commandSnapshot, secrets, appErr := acquireCommandSkill(ctx, a.owner.Scope, source, configSource, loaded)
		if appErr != nil {
			return s, appErr
		}
		directory, protected = commandSnapshot.Directory, secrets
		defer func() {
			if commandSnapshot.Cleanup() != nil {
				resultErr = transportError("skill_cleanup_failed", "cannot remove private skill staging directory", "remove the Wirecmd skill staging directory from the temporary directory")
			}
		}()
	} else {
		snapshot, err := skillacquire.Acquire(ctx, source)
		if err != nil {
			return s, configurationError("skill_acquisition_failed", err.Error(), "check the skill source and retry")
		}
		defer snapshot.Cleanup()
		directory, revision = snapshot.Directory, snapshot.Revision
		if _, err := skillmetadata.Read(directory, s.Name); err != nil {
			return s, configurationError("skill_metadata_invalid", err.Error(), "select a valid skill package")
		}
	}
	if ctx.Err() != nil {
		return s, transportError("skill_sync_canceled", "skill synchronization was canceled", "retry the operation")
	}
	// Only lock after acquisition: a slow or failing remote installer must
	// not block project trust revocation or unrelated regeneration.
	finish, registrationErr := lockProjectSkillPublication(a.owner.Scope, base, dir, configSource)
	if registrationErr != nil {
		return s, registrationErr
	}
	succeeded := false
	defer func() {
		if finish(succeeded) != nil {
			resultErr = skillRegistrationError()
		}
	}()
	published, err := skillpackages.Publish(base, dir, a.owner, directory, skillpackages.Package{SourceID: sourceID, Revision: revision, ProviderVersion: s.RequiredVersion}, protected...)
	if err != nil {
		return s, configurationError("skill_publication_failed", "cannot publish skill package", "check the destination and package contents")
	}
	s.Status = published.State
	if published.Package == nil {
		return s, userActionError("skill_"+s.Status, "cannot replace existing skill package", "resolve the existing destination manually")
	}
	succeeded = true
	s.InstalledRequiredVersion = published.Package.ProviderVersion
	s.InstalledCompatibility = versionCompatibility(published.Package.ProviderVersion, s.ObservedVersion)
	s.Version, s.Revision, s.Digest, s.Path = published.Package.Version, published.Package.Revision, published.Digest, published.Path
	if s.Revision == "" {
		s.Revision = s.Digest
	}
	return s, nil
}

func lockProjectSkillPublication(scope, base, dir string, source configContext) (func(bool) error, *appError) {
	if scope != "project" {
		return func(bool) error { return nil }, nil
	}
	registration, err := skillRegistration(scope, base, dir, source)
	if err != nil {
		return nil, skillRegistrationError()
	}
	unlock, err := skillinstall.LockRegistration(registration, true)
	if err != nil {
		return nil, skillRegistrationError()
	}
	previous, found, err := registeredTarget(registration)
	if err != nil {
		unlock()
		return nil, skillRegistrationError()
	}
	if appErr := recordSkillTarget(registration); appErr != nil {
		unlock()
		return nil, appErr
	}
	return func(success bool) error {
		defer unlock()
		if !success {
			return restoreSkillRegistration(registration, previous, found)
		}
		return nil
	}, nil
}

func syncAssociatedSkills(ctx context.Context, base, dir, scope, selected string, associations []associatedSkill, configSource configContext, loaded *loadedConfiguration, errOut io.Writer) (any, *appError) {
	outcomes := make([]associatedSkillStatus, 0, len(associations))
	var firstErr *appError
	successes := 0
	for _, a := range associations {
		if selected != "" && a.owner.Name != selected {
			continue
		}
		if ctx.Err() != nil {
			return nil, transportError("skill_sync_canceled", "skill synchronization was canceled", "retry the operation")
		}
		var s associatedSkillStatus
		var err *appError
		if selected == "" && a.definition.Source.Kind == config.SkillCommand {
			s, err = inspectAssociatedSkill(base, dir, a)
			if err == nil {
				err = userActionError("skill_explicit_selection_required", "command skill requires explicit selection", "run wirecmd skill sync with -- NAME")
			}
		} else {
			child, cancel := context.WithTimeout(ctx, 2*time.Minute)
			s, err = syncOneAssociatedSkill(child, base, dir, a, configSource, loaded, errOut)
			cancel()
		}
		if err != nil {
			s.Error = bodyFromAppError(err)
			if firstErr == nil {
				firstErr = err
			}
		} else {
			successes++
		}
		outcomes = append(outcomes, s)
	}
	if selected != "" && len(outcomes) == 0 {
		return nil, configurationError("skill_not_found", "configured associated skill was not found", "inspect configured associated skills")
	}
	if successes == 0 && firstErr != nil {
		firstErr.details = map[string]any{"associated_skills": outcomes}
		return nil, firstErr
	}
	return map[string]any{"ok": true, "skill": map[string]any{"scope": scope, "operation": "sync", "partial": firstErr != nil, "associated_skills": outcomes}}, nil
}

func removeAssociatedSkill(base, dir, scope, name string) (any, *appError) {
	if reservedSkillName(name) {
		return nil, invocationError("skill_reserved", "generated skill names are reserved", "select an associated skill name")
	}
	status, err := skillpackages.RemoveNamed(base, dir, scope, name)
	if err != nil {
		return nil, configurationError("skill_removal_failed", "cannot remove managed skill link", "check destination and private state")
	}
	if status.State != "missing" {
		return nil, userActionError("skill_"+status.State, "cannot remove existing skill package", "resolve the existing destination manually")
	}
	return map[string]any{"ok": true, "skill": map[string]any{"scope": scope, "operation": "remove", "name": name, "status": status.State}}, nil
}
