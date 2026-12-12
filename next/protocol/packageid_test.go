package protocol

import "testing"

func TestValidPackageID(t *testing.T) {
	for id, want := range map[string]bool{
		"pluxy/claude": true, "pluxy/openai-compatible": true, "example.com/foo": true, "a/b": true, "a-1/b.2": true,
		"": false, "pluxy": false, "/claude": false, "pluxy/": false, "Pluxy/claude": false,
		"pluxy/claude/x": false, "pluxy/_x": false, "-a/b": false, "a/b c": false, "a/b\n": false,
	} {
		if got := ValidPackageID(id); got != want {
			t.Errorf("ValidPackageID(%q) = %v, want %v", id, got, want)
		}
	}
}
