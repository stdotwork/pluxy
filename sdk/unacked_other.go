//go:build (!linux && !darwin && !windows) || (linux && (386 || s390x))

package sdk

import (
	"net"
	"time"
)

func limitUnacked(c net.Conn, _ time.Duration) net.Conn { return c }
