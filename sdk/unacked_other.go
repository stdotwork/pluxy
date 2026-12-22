//go:build !linux && !darwin && !windows

package sdk

import (
	"net"
	"time"
)

func limitUnacked(c net.Conn, _ time.Duration) net.Conn { return c }
