package testenv

import "testing"

func AddonProfile() string {
	if testing.Short() {
		return "go-short"
	}
	return "release"
}
