//go:build !windows && (!unix || aix || solaris)

package private

import "os"

func tryLock(*os.File) (bool, error) { return true, nil }
