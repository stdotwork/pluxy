package sse

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/stdotwork/pluxy/next/llm"
)

const MaxEvent = llm.MaxNonStreamedReplyBytes

var ErrEventTooLarge = errors.New("sse: event too large")

type Event struct {
	Name string
	ID   string
	Data string
}

type Reader struct {
	r       *bufio.Reader
	max     int
	afterCR bool
	started bool
}

func NewReader(r io.Reader) *Reader { return &Reader{r: bufio.NewReader(r), max: MaxEvent} }

func (r *Reader) Next() (Event, error) {
	var ev Event
	var data bytes.Buffer
	hasData := false
	size := 0
	for {
		line, err := r.readLine(&size)
		if err == io.EOF && hasData {
			ev.Data = data.String()
			return ev, nil
		}
		if err != nil {
			return Event{}, err
		}
		if !r.started {
			r.started = true
			line = strings.TrimPrefix(line, "\ufeff")
		}
		if line == "" {
			if !hasData {
				ev = Event{}
				size = 0
				continue
			}
			ev.Data = data.String()
			return ev, nil
		}
		if strings.HasPrefix(line, ":") {
			continue
		}
		field, value, _ := strings.Cut(line, ":")
		value = strings.TrimPrefix(value, " ")
		switch field {
		case "data":
			if hasData {
				data.WriteByte('\n')
			}
			data.WriteString(value)
			hasData = true
		case "event":
			ev.Name = value
		case "id":
			ev.ID = value
		}
	}
}

func (r *Reader) readLine(size *int) (string, error) {
	var line []byte
	for {
		if r.r.Buffered() == 0 {
			if _, err := r.r.Peek(1); err != nil {
				if err == io.EOF && len(line) > 0 {
					return "", io.ErrUnexpectedEOF
				}
				return "", err
			}
		}
		buf, _ := r.r.Peek(r.r.Buffered())
		if r.afterCR {
			r.afterCR = false
			if buf[0] == '\n' {
				_, _ = r.r.Discard(1)
				continue
			}
		}
		i := bytes.IndexAny(buf, "\r\n")
		if i < 0 {
			*size += len(buf)
			if *size > r.max {
				return "", ErrEventTooLarge
			}
			line = append(line, buf...)
			_, _ = r.r.Discard(len(buf))
			continue
		}
		*size += i + 1
		if *size > r.max {
			return "", ErrEventTooLarge
		}
		line = append(line, buf[:i]...)
		r.afterCR = buf[i] == '\r'
		_, _ = r.r.Discard(i + 1)
		return string(line), nil
	}
}

func WriteData(w io.Writer, data []byte) error {
	if bytes.ContainsAny(data, "\r\n") {
		return fmt.Errorf("sse: data contains a newline")
	}
	buf := make([]byte, 0, len(data)+8)
	buf = append(buf, "data: "...)
	buf = append(buf, data...)
	buf = append(buf, "\n\n"...)
	_, err := w.Write(buf)
	return err
}

func ValidName(name string) bool {
	if name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if !('a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || c == '_' || c == '.' || c == '-') {
			return false
		}
	}
	return true
}

func WriteJSON(w io.Writer, name string, data []byte) error {
	if name != "" && !ValidName(name) {
		return fmt.Errorf("sse: event name %q is not a name", name)
	}
	var buf bytes.Buffer
	buf.Grow(len(data) + len(name) + 16)
	if name != "" {
		buf.WriteString("event: ")
		buf.WriteString(name)
		buf.WriteByte('\n')
	}
	buf.WriteString("data: ")
	if err := json.Compact(&buf, data); err != nil {
		return err
	}
	buf.WriteString("\n\n")
	_, err := w.Write(buf.Bytes())
	return err
}
