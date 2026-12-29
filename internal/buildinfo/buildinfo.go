// Package buildinfo reports the version embedded in the Wirecmd executable.
package buildinfo

import (
	"regexp"
	"runtime/debug"
	"strings"
)

const developmentVersion = "dev"

var readBuildInfo = debug.ReadBuildInfo

// Version returns the module version embedded by the Go toolchain. Local,
// unversioned builds consistently identify themselves as dev.
func Version() string {
	info, ok := readBuildInfo()
	return version(info, ok)
}

var pseudoRevision = regexp.MustCompile(`[.-][0-9]{14}-([0-9a-f]{12})$`)

// DocumentationRef selects the corresponding repository tag or commit when
// build information provides one. Unversioned builds without a VCS revision
// can only refer to the current documentation on main.
func DocumentationRef() string {
	info, ok := readBuildInfo()
	return documentationRef(info, ok)
}

func documentationRef(info *debug.BuildInfo, ok bool) string {
	if version := version(info, ok); version != developmentVersion {
		ref, _, _ := strings.Cut(version, "+")
		if match := pseudoRevision.FindStringSubmatch(ref); match != nil {
			return match[1]
		}
		return ref
	}
	if ok && info != nil {
		for _, setting := range info.Settings {
			if setting.Key == "vcs.revision" && setting.Value != "" {
				return setting.Value
			}
		}
	}
	return "main"
}

func version(info *debug.BuildInfo, ok bool) string {
	if !ok || info == nil || info.Main.Version == "" || info.Main.Version == "(devel)" {
		return developmentVersion
	}
	// Builds made from a VCS checkout carry vcs.* settings. Go 1.24 and newer
	// may also synthesize a pseudo-version for them, but they are still local
	// development builds rather than an installed module release.
	for _, setting := range info.Settings {
		if setting.Key == "vcs" {
			return developmentVersion
		}
	}
	return info.Main.Version
}
