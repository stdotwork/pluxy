package core

import (
	"path/filepath"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/logfile"
	pt "github.com/stdotwork/pluxy/next/internal/private/privatetest"
)

func mainLogCannotBeEmptied(t *testing.T, _ *Core, logsDir string) {
	t.Helper()
	me, _ := pt.ThisUser(t)
	mainPath := filepath.Join(logsDir, logfile.Main)
	pt.Icacls(t, mainPath, "/deny", "*"+me+":(WD,AD)")
	t.Cleanup(func() { pt.Icacls(t, mainPath, "/remove:d", "*"+me) })
}
