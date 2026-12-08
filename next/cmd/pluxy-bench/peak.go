package main

import (
	"fmt"
	"os"
	"slices"
)

type ReplyPeakProcess struct {
	Name                 string  `json:"name"`
	PID                  int     `json:"pid"`
	PeakMiB              float64 `json:"peak_mib"`
	RSSMiB               float64 `json:"rss_mib"`
	PeakPerReply         float64 `json:"peak_per_reply"`
	PeakNotReset         bool    `json:"peak_not_reset,omitempty"`
	StartedDuringRequest bool    `json:"started_during_request,omitempty"`
	NotRead              bool    `json:"not_read,omitempty"`
}

type ReplyPeak struct {
	ReplyBytes int                `json:"reply_bytes"`
	Processes  []ReplyPeakProcess `json:"processes"`
}

type replyPeakProbe struct {
	rootPID  int
	names    map[int]string
	notReset map[int]bool
}

func resetPeakRSS(pid int) error {
	f, err := os.OpenFile(fmt.Sprintf("/proc/%d/clear_refs", pid), os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	if _, err := f.WriteString("5"); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func startReplyPeak(rootPID int) *replyPeakProbe {
	probe := &replyPeakProbe{rootPID: rootPID, names: map[int]string{}, notReset: map[int]bool{}}
	for _, p := range discoverProcessTree(rootPID) {
		probe.names[p.pid] = p.name
		if resetPeakRSS(p.pid) != nil {
			probe.notReset[p.pid] = true
		}
	}
	return probe
}

func (p *replyPeakProbe) finish(replyBytes int) *ReplyPeak {
	out := &ReplyPeak{ReplyBytes: replyBytes}
	seen := map[int]bool{}
	for _, proc := range discoverProcessTree(p.rootPID) {
		seen[proc.pid] = true
		_, existed := p.names[proc.pid]
		row := ReplyPeakProcess{Name: proc.name, PID: proc.pid, StartedDuringRequest: !existed, PeakNotReset: p.notReset[proc.pid]}
		peakKB, okPeak := readProcStatusKB(proc.pid, "VmHWM:")
		rssKB, okRSS := readProcStatusKB(proc.pid, "VmRSS:")
		if !okPeak || !okRSS {
			row.NotRead = true
		} else {
			row.PeakMiB = float64(peakKB) / 1024
			row.RSSMiB = float64(rssKB) / 1024
			row.PeakPerReply = float64(peakKB) * 1024 / float64(replyBytes)
		}
		out.Processes = append(out.Processes, row)
	}
	for pid, name := range p.names {
		if !seen[pid] {
			out.Processes = append(out.Processes, ReplyPeakProcess{Name: name, PID: pid, PeakNotReset: p.notReset[pid], NotRead: true})
		}
	}
	slices.SortFunc(out.Processes, func(a, b ReplyPeakProcess) int { return a.PID - b.PID })
	return out
}
