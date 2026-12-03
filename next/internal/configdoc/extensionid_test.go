package configdoc

import (
	"testing"

	"github.com/stdotwork/pluxy/next/internal/host"
)

func TestModelNamesTakeTheSameExtensionIDsAsTheHost(t *testing.T) {
	for _, id := range []string{
		"pluxy/claude", "pluxy/openai-compatible", "example.com/foo", "a/b", "a-1/b.2",
		"", "pluxy", "/claude", "pluxy/", "Pluxy/claude", "pluxy/claude/x", "pluxy/_x", "-a/b", "a/b c",
	} {
		if got, want := extensionID.MatchString(id), host.ValidID(id); got != want {
			t.Errorf("%q: model_names takes it = %v, the host takes it = %v", id, got, want)
		}
	}
}
