package main

import (
	"fmt"
	"runtime/debug"
)

// versionString reports the version the toolchain stamped into the binary.
func versionString() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "unknown"
	}
	return versionFrom(info)
}

// versionFrom renders a build's version: the module version when the toolchain
// stamped one, else a devel string built from the VCS revision (suffixed -dirty
// when the tree had uncommitted changes). go build stamps the tag of a tagged
// commit, so release archives and go install report the same version.
func versionFrom(info *debug.BuildInfo) string {
	if v := info.Main.Version; v != "" && v != "(devel)" {
		return v
	}
	var rev, mod string
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			rev = s.Value
		case "vcs.modified":
			mod = s.Value
		}
	}
	if rev == "" {
		return "devel"
	}
	if len(rev) > 12 {
		rev = rev[:12]
	}
	if mod == "true" {
		rev += "-dirty"
	}
	return "devel+" + rev
}

func printVersion() {
	fmt.Println("claude-pr " + versionString())
}
