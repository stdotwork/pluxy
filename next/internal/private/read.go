package private

import "os"

func Open(name string) (*os.File, error) { return openShared(name) }

func ReadFile(name string) ([]byte, error) { return readShared(name) }
