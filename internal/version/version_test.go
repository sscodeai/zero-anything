package version

import (
	"runtime/debug"
	"strings"
	"testing"
)

func TestFormat(t *testing.T) {
	tests := []struct {
		name string
		info *debug.BuildInfo
		want string
	}{
		{
			name: "nil info",
			info: nil,
			want: "zero-anything unknown",
		},
		{
			name: "version and revision with dirty flag",
			info: &debug.BuildInfo{
				Main: debug.Module{Version: "v0.1.0"},
				Settings: []debug.BuildSetting{
					{Key: "vcs.revision", Value: "0123456789abcdef"},
					{Key: "vcs.modified", Value: "true"},
				},
			},
			want: "zero-anything v0.1.0 (0123456789ab-dirty)",
		},
		{
			name: "clean revision",
			info: &debug.BuildInfo{
				Main:     debug.Module{Version: "v1.2.3"},
				Settings: []debug.BuildSetting{{Key: "vcs.revision", Value: "abcdef1234567890"}, {Key: "vcs.modified", Value: "false"}},
			},
			want: "zero-anything v1.2.3 (abcdef123456)",
		},
		{
			name: "devel without vcs metadata",
			info: &debug.BuildInfo{Main: debug.Module{Version: "(devel)"}},
			want: "zero-anything devel",
		},
		{
			name: "empty version without vcs metadata",
			info: &debug.BuildInfo{},
			want: "zero-anything devel",
		},
		{
			name: "dirty without revision",
			info: &debug.BuildInfo{
				Main:     debug.Module{Version: "v0.2.0"},
				Settings: []debug.BuildSetting{{Key: "vcs.modified", Value: "true"}},
			},
			want: "zero-anything v0.2.0 (dirty)",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Format(tt.info); got != tt.want {
				t.Fatalf("Format = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestStringReturnsPrefix(t *testing.T) {
	got := String()
	if !strings.HasPrefix(got, "zero-anything ") {
		t.Fatalf("String = %q, want zero-anything prefix", got)
	}
}
