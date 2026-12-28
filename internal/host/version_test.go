package host

import "testing"

func TestCompareVersionsFollowsSemanticVersionPrecedence(t *testing.T) {
	ascending := []string{
		"0.9.0", "1.0.0-18446744073709551616", "1.0.0-99999999999999999999", "1.0.0-100000000000000000000", "1.0.0-1a",
		"1.0.0-alpha", "1.0.0-alpha.1", "1.0.0-alpha.beta", "1.0.0-beta", "1.0.0-beta.2",
		"1.0.0-beta.11", "1.0.0-rc.1", "1.0.0", "1.0.1", "1.2.0", "1.10.0", "2.0.0",
	}
	for i, a := range ascending {
		for j, b := range ascending {
			want := 0
			if i < j {
				want = -1
			} else if i > j {
				want = 1
			}
			if got, ok := CompareVersions(a, b); !ok || got != want {
				t.Errorf("CompareVersions(%q, %q) = %d, %v; want %d", a, b, got, ok, want)
			}
		}
	}
}

func TestCompareVersionsIgnoresBuildAndRefusesOtherForms(t *testing.T) {
	if got, ok := CompareVersions("1.0.0+build.2", "1.0.0+build.1"); !ok || got != 0 {
		t.Errorf("versions that differ only in build: %d, %v; want equal", got, ok)
	}
	for _, v := range []string{"1.0", "v1.0.0", "1.0.0.0", "latest", "1.0.0-", "1.0.0_rc1", "99999999999999999999.0.0"} {
		if _, ok := CompareVersions(v, "1.0.0"); ok {
			t.Errorf("%q compared as a semantic version", v)
		}
		if _, ok := CompareVersions("1.0.0", v); ok {
			t.Errorf("%q compared as a semantic version", v)
		}
	}
}
