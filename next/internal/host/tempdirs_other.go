//go:build !unix

package host

import "time"

func sweepStale(string, time.Time) {}
