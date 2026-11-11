// Package version reports which build of Open Rescue is running, so problem
// reports can name an exact version.
package version

import (
	"runtime/debug"
	"sync"
)

// Number is the release version. Bump it when a milestone or release lands
// (see "Releasing a version" in CLAUDE.md).
const Number = "0.5.0"

// Commit can be overridden at link time:
//
//	go build -ldflags "-X github.com/leethobbit/open-rescue/internal/version.Commit=abc1234"
//
// Otherwise it comes from the VCS info Go embeds when building inside a git checkout.
var Commit = ""

// Info describes the running build.
type Info struct {
	Number    string
	Commit    string // short hash, "" when unknown
	BuiltAt   string // commit time (RFC 3339), "" when unknown
	Modified  bool   // built from a working tree with uncommitted changes
	GoVersion string
}

var get = sync.OnceValue(func() Info {
	info := Info{Number: Number, Commit: Commit}
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return info
	}
	info.GoVersion = bi.GoVersion
	for _, s := range bi.Settings {
		switch s.Key {
		case "vcs.revision":
			if info.Commit == "" {
				info.Commit = s.Value
			}
		case "vcs.time":
			info.BuiltAt = s.Value
		case "vcs.modified":
			info.Modified = s.Value == "true"
		}
	}
	if len(info.Commit) > 7 {
		info.Commit = info.Commit[:7]
	}
	return info
})

// Get returns the running build's info.
func Get() Info { return get() }

// String is the compact form shown in the UI, e.g. "v0.2.0 (bbb5702)" or
// "v0.2.0 (bbb5702, modified)".
func (i Info) String() string {
	s := "v" + i.Number
	switch {
	case i.Commit != "" && i.Modified:
		s += " (" + i.Commit + ", modified)"
	case i.Commit != "":
		s += " (" + i.Commit + ")"
	case i.Modified:
		s += " (modified)"
	}
	return s
}
