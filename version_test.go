package main

import (
	"runtime/debug"
	"testing"
)

func TestVersionFrom(t *testing.T) {
	const rev = "0123456789abcdef0123456789abcdef01234567"
	tests := []struct {
		name     string
		version  string
		settings []debug.BuildSetting
		want     string
	}{
		{name: "tagged build", version: "v0.1.1", want: "v0.1.1"},
		{
			name:     "module version wins over vcs settings",
			version:  "v0.2.0-0.20261216000000-0123456789ab+dirty",
			settings: []debug.BuildSetting{{Key: "vcs.revision", Value: rev}, {Key: "vcs.modified", Value: "true"}},
			want:     "v0.2.0-0.20261216000000-0123456789ab+dirty",
		},
		{
			name:     "devel with revision",
			version:  "(devel)",
			settings: []debug.BuildSetting{{Key: "vcs.revision", Value: rev}, {Key: "vcs.modified", Value: "false"}},
			want:     "devel+0123456789ab",
		},
		{
			name:     "devel with modified tree",
			version:  "(devel)",
			settings: []debug.BuildSetting{{Key: "vcs.revision", Value: rev}, {Key: "vcs.modified", Value: "true"}},
			want:     "devel+0123456789ab-dirty",
		},
		{
			name:     "short revision kept whole",
			settings: []debug.BuildSetting{{Key: "vcs.revision", Value: "abc"}},
			want:     "devel+abc",
		},
		{name: "no vcs info", version: "(devel)", want: "devel"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			info := &debug.BuildInfo{Main: debug.Module{Version: tt.version}, Settings: tt.settings}
			if got := versionFrom(info); got != tt.want {
				t.Errorf("versionFrom() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestVersionStringNonEmpty(t *testing.T) {
	if got := versionString(); got == "" {
		t.Error("versionString() = empty, want a module or devel version")
	}
}
