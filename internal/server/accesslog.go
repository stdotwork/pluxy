package server

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"time"
)

const statusClientLeft = 499

type accessState struct {
	trace      *trace
	reply      *statusWriter
	clientLeft bool
}

type accessStateKey struct{}

func withAccessState(r *http.Request, s *accessState) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), accessStateKey{}, s))
}

func accessStateOf(r *http.Request) *accessState {
	s, _ := r.Context().Value(accessStateKey{}).(*accessState)
	return s
}

func noteClientLeft(r *http.Request) {
	s := accessStateOf(r)
	if s == nil || s.reply.status != 0 || r.Context().Err() == nil {
		return
	}
	if t := traceOf(r); t != nil && t.running.byOperator() {
		return
	}
	s.clientLeft = true
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(p)
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func accessLog(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w}
		state := &accessState{reply: sw}
		h(sw, withAccessState(r, state))
		status := sw.status
		if state.clientLeft {
			status = statusClientLeft
		}
		writeAccessLine(status, start, r, state.trace)
	}
}

func writeAccessLine(status int, start time.Time, r *http.Request, t *trace) {
	if status == 0 {
		status = http.StatusOK
	}
	latency := time.Since(start)
	if latency > time.Minute {
		latency = latency.Truncate(time.Second)
	} else {
		latency = latency.Truncate(time.Millisecond)
	}
	client := "-"
	if a := ClientIP(r); a.IsValid() {
		client = a.String()
	}
	traceID, account := "-", "-"
	if t != nil {
		traceID = t.id
		if t.account != "" {
			account = logField(t.account)
		}
	}
	line := fmt.Sprintf("%d | %s | %s | %s %s | %s | %s", status, latency, client, r.Method, logField(r.URL.Path), traceID, account)
	if t != nil && t.sizeError != "" {
		line += " | " + t.sizeError
	}
	if status >= http.StatusBadRequest && status != statusClientLeft {
		log.Printf("warning: %s", line)
		return
	}
	log.Print(line)
}
