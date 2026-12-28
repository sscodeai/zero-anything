// Package version formats build metadata for the zero-anything command-line tools.
package version

import (
	"runtime/debug"
	"strings"
)

// String returns a human-readable build version from the binary's embedded build info.
func String() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "zero-anything unknown"
	}
	return Format(info)
}

// Format renders the module version and VCS metadata from a BuildInfo value.
func Format(info *debug.BuildInfo) string {
	if info == nil {
		return "zero-anything unknown"
	}
	ver := info.Main.Version
	if ver == "" || ver == "(devel)" {
		ver = "devel"
	}
	var rev, dirty string
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			rev = s.Value
		case "vcs.modified":
			if s.Value == "true" {
				dirty = "-dirty"
			}
		}
	}
	out := "zero-anything " + ver
	if rev != "" {
		if len(rev) > 12 {
			rev = rev[:12]
		}
		out += " (" + rev + dirty + ")"
	} else if dirty != "" {
		out += " (" + strings.TrimPrefix(dirty, "-") + ")"
	}
	return out
}
