// Package version reports which build of magpie is running.
package version

import "runtime/debug"

// Version is the release version. Release builds set it with
//
//	go build -ldflags "-X github.com/sudeatesoglu/pixmagpie/internal/version.Version=v0.1.0"
//
// and development builds keep "dev".
var Version = "dev"

// Info describes the running build.
type Info struct {
	Version   string
	Commit    string
	Modified  bool
	GoVersion string
}

// Get returns the version of the running binary.
func Get() Info {
	bi, ok := debug.ReadBuildInfo()
	return fromBuildInfo(Version, bi, ok)
}

// fromBuildInfo is Get without the global lookups, so tests can feed
// it any build info.
func fromBuildInfo(version string, bi *debug.BuildInfo, ok bool) Info {
	info := Info{Version: version, Commit: "unknown"}
	if !ok || bi == nil {
		return info
	}
	info.GoVersion = bi.GoVersion
	for _, s := range bi.Settings {
		switch s.Key {
		case "vcs.revision":
			info.Commit = s.Value
		case "vcs.modified":
			info.Modified = s.Value == "true"
		}
	}
	return info
}
