package sdk

import "time"

const sleepJump = 5 * time.Second

var clockStart = time.Now()

func wallClockLead() time.Duration {
	now := time.Now()
	return now.Round(0).Sub(clockStart.Round(0)) - now.Sub(clockStart)
}

type sleepWatch struct{ lead time.Duration }

func (w *sleepWatch) slept() bool {
	before := w.lead
	w.lead = wallClockLead()
	return w.lead-before > sleepJump
}
