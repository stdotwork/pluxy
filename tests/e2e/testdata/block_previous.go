package selfupdate

import (
	"errors"
	"os"
)

func init() {
	if os.Getenv("PLUXY_TEST_BLOCK_PREVIOUS") == "1" {
		realRename := rename
		rename = func(root *os.Root, from, to string) error {
			if to == PreviousName {
				return errors.New("blocked saving previous")
			}
			return realRename(root, from, to)
		}
	}
}
