package server

import (
	"fmt"
	"sync"
	"time"

	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

const (
	slowUploadAfter   = 10 * time.Second
	uploadStalled     = 15 * time.Second
	uploadRateSeconds = 10
	uploadEpisodeGap  = 10 * time.Minute
)

type requestUpload struct {
	sent, size int64
	began      time.Time
	reported   time.Time
}

func (u requestUpload) running() bool { return u.sent < u.size }

func (u requestUpload) slow(now time.Time) bool {
	return u.running() && now.Sub(u.began) >= slowUploadAfter && now.Sub(u.reported) < uploadStalled
}

type uploadLink struct {
	mu       sync.Mutex
	seconds  [uploadRateSeconds]uploadSecond
	lastFull time.Time
	onFull   func(management.UploadLink)
}

type uploadSecond struct {
	at    int64
	bytes int64
}

func (l *uploadLink) sent(bytes int64, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	at := now.Unix()
	s := &l.seconds[at%uploadRateSeconds]
	if s.at != at {
		*s = uploadSecond{at: at}
	}
	s.bytes += bytes
}

func (l *uploadLink) bytesPerSecond(now time.Time) int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	var sum int64
	for _, s := range l.seconds {
		if age := now.Unix() - s.at; age > 0 && age < uploadRateSeconds {
			sum += s.bytes
		}
	}
	return sum / (uploadRateSeconds - 1)
}

func (l *uploadLink) startsEpisode(now time.Time) func(management.UploadLink) {
	l.mu.Lock()
	defer l.mu.Unlock()
	quiet := now.Sub(l.lastFull)
	l.lastFull = now
	if quiet < uploadEpisodeGap {
		return nil
	}
	return l.onFull
}

func (q *Requests) OnUploadLinkFull(f func(management.UploadLink)) {
	q.link.mu.Lock()
	defer q.link.mu.Unlock()
	q.link.onFull = f
}

func (e *running) uploaded(u protocol.Upload, now time.Time) {
	e.mu.Lock()
	before := e.upload
	if before.size != u.Size || u.Sent < before.sent {
		before = requestUpload{began: now}
	}
	e.upload = requestUpload{sent: u.Sent, size: u.Size, began: before.began, reported: now}
	slow := e.upload.slow(now)
	e.mu.Unlock()
	if e.link == nil {
		return
	}
	e.link.sent(u.Sent-before.sent, now)
	if slow && e.uploadSlow != nil {
		e.uploadSlow(now)
	}
}

func (q *Requests) uploadSlow(now time.Time) {
	full := q.uploadLinkAt(now)
	if full == nil {
		return
	}
	if tell := q.link.startsEpisode(now); tell != nil {
		tell(*full)
	}
}

func (q *Requests) UploadLink() *management.UploadLink {
	if q == nil {
		return nil
	}
	return q.uploadLinkAt(time.Now())
}

func (q *Requests) uploadLinkAt(now time.Time) *management.UploadLink {
	uploading, slow := 0, false
	q.mu.Lock()
	for _, e := range q.open {
		e.mu.Lock()
		if e.upload.running() && !e.replying.Load() {
			uploading++
			slow = slow || e.upload.slow(now)
		}
		e.mu.Unlock()
	}
	q.mu.Unlock()
	rate := q.link.bytesPerSecond(now)
	if !slow || rate == 0 {
		return nil
	}
	return &management.UploadLink{Requests: uploading, BytesPerSecond: rate, Notice: uploadLinkNotice(uploading, rate)}
}

func uploadLinkNotice(requests int, rate int64) string {
	what := "1 request is still uploading"
	if requests != 1 {
		what = fmt.Sprintf("%d requests are still uploading", requests)
	}
	return fmt.Sprintf("Your upload link is full: %s, at %s a second in all. pluxy keeps them going, but replies start later until the link is free", what, uploadSize(rate))
}

func uploadSize(bytes int64) string {
	if bytes >= 1_000_000 {
		return fmt.Sprintf("%.1f MB", float64(bytes)/1e6)
	}
	return fmt.Sprintf("%d KB", max(1, bytes/1000))
}
