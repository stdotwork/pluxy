package core

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"

	"github.com/stdotwork/pluxy/internal/keptfile"
	"github.com/stdotwork/pluxy/internal/private"
	"github.com/stdotwork/pluxy/management"
)

func (c *Core) stateTrouble() []string {
	notices := c.cannotSave()
	if c.home != nil && c.creds != nil {
		if why := c.renewalPause(); why != "" {
			notices = append(notices, why+" "+management.RenewalChoices)
		}
	}
	if c.home != nil && c.home.Broken() != nil {
		notices = append(notices, "Linked devices cannot connect: "+cleanText(c.home.Broken().Error()))
	}
	if c.home != nil && c.home.Restored() != "" {
		notices = append(notices, c.home.Restored())
	}
	notices = append(notices, keptfile.Notices(StateDir(c.opts.ConfigPath), c.pkgDir)...)
	if link := c.requests.UploadLink(); link != nil {
		notices = append(notices, link.Notice)
	}
	return notices
}

func (c *Core) cannotSave() []string {
	folders := []string{filepath.Dir(c.opts.ConfigPath)}
	if s := c.cur.Load(); s != nil && s.Config.CredentialsDir != "" {
		folders = append(folders, s.Config.CredentialsDir)
	}
	failing := private.Failing(folders...)
	if len(failing) == 0 {
		return nil
	}
	why := failing[0].Err
	var at *fs.PathError
	if errors.As(why, &at) {
		why = at.Err
	}
	return []string{fmt.Sprintf("pluxy cannot save in %s: %s. It keeps working, but changes are refused and new usage may be lost until you free some space or make the folder writable",
		failing[0].Path, cleanText(why.Error()))}
}
