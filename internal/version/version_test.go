package version

import (
	"runtime/debug"
	"testing"
)

func TestFromBuildInfo(t *testing.T) {
	tests := []struct {
		name string
		bi   *debug.BuildInfo
		ok   bool
		want Info
	}{
		{
			name: "no build info",
			want: Info{Version: "dev", Commit: "unknown"},
		},
		{
			name: "clean checkout",
			bi: &debug.BuildInfo{
				GoVersion: "go1.27.5",
				Settings: []debug.BuildSetting{
					{Key: "vcs.revision", Value: "abc123"},
					{Key: "vcs.modified", Value: "false"},
				},
			},
			ok:   true,
			want: Info{Version: "dev", Commit: "abc123", GoVersion: "go1.27.5"},
		},
		{
			name: "uncommitted changes",
			bi: &debug.BuildInfo{
				GoVersion: "go1.27.5",
				Settings: []debug.BuildSetting{
					{Key: "vcs.revision", Value: "abc123"},
					{Key: "vcs.modified", Value: "true"},
				},
			},
			ok:   true,
			want: Info{Version: "dev", Commit: "abc123", Modified: true, GoVersion: "go1.27.5"},
		},
		{
			name: "go install from the module proxy",
			bi: &debug.BuildInfo{
				GoVersion: "go1.26.12",
				Main:      debug.Module{Version: "v0.0.0-20261220221245-0ed4cdd1a2b3"},
			},
			ok:   true,
			want: Info{Version: "v0.0.0-20261220221245-0ed4cdd1a2b3", Commit: "unknown", GoVersion: "go1.26.12"},
		},
		{
			name: "checkout build says (devel)",
			bi:   &debug.BuildInfo{GoVersion: "go1.27.5", Main: debug.Module{Version: "(devel)"}},
			ok:   true,
			want: Info{Version: "dev", Commit: "unknown", GoVersion: "go1.27.5"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := fromBuildInfo("dev", tt.bi, tt.ok)
			if got != tt.want {
				t.Errorf("fromBuildInfo() = %+v, want %+v", got, tt.want)
			}
		})
	}
}
