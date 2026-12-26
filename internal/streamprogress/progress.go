package streamprogress

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

func Limit(idle time.Duration) time.Duration { return 3 * idle }

func Message(limit time.Duration) string {
	return fmt.Sprintf("the provider sent only heartbeats and made no progress for %s", limit)
}

func heartbeat(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "ping", "pong", "heartbeat", "keepalive", "keep-alive", "keep_alive":
		return true
	}
	return false
}

func Heartbeat(data []byte) bool {
	data = bytes.TrimSpace(data)
	if len(data) == 0 {
		return true
	}
	if data[0] != '{' {
		return len(data) <= 16 && heartbeat(string(data))
	}
	if !bytes.Contains(data, []byte(`"type"`)) {
		return false
	}
	var head struct {
		Type string `json:"type"`
	}
	return json.Unmarshal(data, &head) == nil && heartbeat(head.Type)
}

type SSE struct {
	line, data                     []byte
	long, afterCR, ping, largeData bool
}

func (s *SSE) Progress(chunk []byte) bool {
	const maxLine = 4096
	progress := false
	for len(chunk) > 0 {
		if s.afterCR {
			s.afterCR = false
			if chunk[0] == '\n' {
				chunk = chunk[1:]
				continue
			}
		}
		i := bytes.IndexAny(chunk, "\r\n")
		if i < 0 {
			i = len(chunk)
		}
		n := min(maxLine-len(s.line), i)
		s.line = append(s.line, chunk[:n]...)
		s.long = s.long || n < i
		if i == len(chunk) {
			break
		}
		s.afterCR = chunk[i] == '\r'
		chunk = chunk[i+1:]
		line := bytes.TrimPrefix(s.line, []byte("\xef\xbb\xbf"))
		field, value, _ := bytes.Cut(line, []byte(":"))
		switch string(field) {
		case "":
			if len(line) == 0 {
				progress = progress || !s.ping && (s.largeData || !Heartbeat(s.data))
				s.ping, s.largeData, s.data = false, false, s.data[:0]
			}
		case "event":
			s.ping = heartbeat(string(value))
		case "data":
			if s.long || len(s.data)+len(value) > maxLine {
				s.largeData = true
			} else {
				s.data = append(s.data, value...)
				s.data = append(s.data, '\n')
			}
		}
		s.line, s.long = s.line[:0], false
	}
	return progress
}
