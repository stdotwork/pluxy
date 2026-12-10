package packages

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/host"
	"github.com/stdotwork/pluxy/next/internal/private"
)

func TestReplayWaitsOutAReaderInTheFolderItMovesAside(t *testing.T) {
	r := replaceInstalled(t)
	reader, err := private.Open(filepath.Join(r.final, host.ManifestFile))
	if err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(100*time.Millisecond, func() { reader.Close() })
	r.replayAndCheck(t, true)
}
