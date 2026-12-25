package server

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func TestAFullUploadLinkIsShownAndToldOnce(t *testing.T) {
	q := NewRequests()
	var told []management.UploadLink
	q.OnUploadLinkFull(func(l management.UploadLink) { told = append(told, l) })
	start := time.Now()
	var open []*running
	for _, id := range []string{"a", "b"} {
		_, cancel := context.WithCancel(context.Background())
		e := &running{id: id, start: start, cancel: cancel}
		q.add(e)
		open = append(open, e)
	}
	const size, each = 2_000_000, 50_000
	send := func(from, to int) {
		for s := from; s <= to; s++ {
			for _, e := range open {
				e.uploaded(protocol.Upload{Sent: int64(s+1) * each, Size: size}, start.Add(time.Duration(s)*time.Second))
			}
		}
	}

	send(0, 9)
	if l := q.uploadLinkAt(start.Add(9 * time.Second)); l != nil || len(told) != 0 {
		t.Fatalf("after 9 seconds: %+v, told %d times; want an upload to be slow only after %s", l, len(told), slowUploadAfter)
	}
	send(10, 20)
	l := q.uploadLinkAt(start.Add(20 * time.Second))
	if l == nil || l.Requests != 2 || l.BytesPerSecond != 2*each {
		t.Fatalf("after 20 seconds: %+v, want 2 requests at %d bytes a second", l, 2*each)
	}
	if !strings.HasPrefix(l.Notice, "Your upload link is full: 2 requests are still uploading, at 100 KB a second") {
		t.Errorf("notice = %q", l.Notice)
	}
	if len(told) != 1 {
		t.Errorf("told %d times, want once", len(told))
	}
	v := q.List()[0]
	if v.State != management.RequestUploading || v.Upload == nil || v.Upload.Sent != 21*each || v.Upload.Size != size {
		t.Errorf("an uploading request reads %q, %+v", v.State, v.Upload)
	}
	if l := q.uploadLinkAt(start.Add(40 * time.Second)); l != nil {
		t.Errorf("uploads that stopped moving read as a full link: %+v", l)
	}

	for _, e := range open {
		e.uploaded(protocol.Upload{Sent: size, Size: size}, start.Add(41*time.Second))
	}
	if l := q.uploadLinkAt(start.Add(41 * time.Second)); l != nil {
		t.Errorf("finished uploads read as a full link: %+v", l)
	}
	if v := q.List()[0]; v.State != management.RequestWaiting || v.Upload != nil {
		t.Errorf("a sent request reads %q, %+v, want waiting", v.State, v.Upload)
	}
}
