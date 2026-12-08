package sdk

import (
	"errors"
	"io"
	"net"
	"os"
	"testing"
	"time"
)

func TestLostCloseConnKeepsDataEOFAndDeadlines(t *testing.T) {
	ours, theirs := net.Pipe()
	conn := &lostCloseConn{Conn: ours}
	defer conn.Close()
	go func() {
		_, _ = theirs.Write([]byte("frame"))
		time.Sleep(recheckLostClose + recheckLostClose/2)
		_, _ = theirs.Write([]byte(" after a recheck"))
		theirs.Close()
	}()
	got, err := io.ReadAll(conn)
	if err != nil || string(got) != "frame after a recheck" {
		t.Fatalf("read %q, %v; want every byte, then EOF", got, err)
	}

	ours, theirs = net.Pipe()
	defer theirs.Close()
	conn = &lostCloseConn{Conn: ours}
	defer conn.Close()
	for _, set := range []func(time.Time) error{conn.SetDeadline, conn.SetReadDeadline} {
		if err := set(time.Now().Add(100 * time.Millisecond)); err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		if _, err := conn.Read(make([]byte, 1)); !errors.Is(err, os.ErrDeadlineExceeded) {
			t.Fatalf("read past a deadline = %v, want it exceeded", err)
		}
		if took := time.Since(start); took > recheckLostClose/2 {
			t.Errorf("a read with a 100ms deadline took %v", took)
		}
	}
}
