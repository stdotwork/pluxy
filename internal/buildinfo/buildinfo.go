package buildinfo

import (
	"fmt"
	"runtime/debug"
)

var (
	Version string
	Commit  string
	Date    string

	ModuleVersion string
	BundledIndex  string
)

func Get() (version, commit, date string) {
	version, commit, date = Version, Commit, Date
	if bi, ok := debug.ReadBuildInfo(); ok {
		if version == "" && bi.Main.Version != "" && bi.Main.Version != "(devel)" {
			version = bi.Main.Version
		}
		for _, s := range bi.Settings {
			switch {
			case s.Key == "vcs.revision" && commit == "":
				commit = s.Value
			case s.Key == "vcs.time" && date == "":
				date = s.Value
			}
		}
	}
	if version == "" {
		version = "dev"
	}
	if commit == "" {
		commit = "unknown"
	}
	if date == "" {
		date = "unknown"
	}
	return version, commit, date
}

func Line() string {
	return Format(Get())
}

func Format(version, commit, date string) string {
	known := func(v string) bool { return v != "" && v != "unknown" }
	switch {
	case known(commit) && known(date):
		return fmt.Sprintf("pluxy %s (%s, %s)", version, commit, date)
	case known(commit):
		return fmt.Sprintf("pluxy %s (%s)", version, commit)
	case known(date):
		return fmt.Sprintf("pluxy %s (built %s)", version, date)
	}
	return fmt.Sprintf("pluxy %s (no commit or build date recorded)", version)
}
