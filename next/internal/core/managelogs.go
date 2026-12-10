package core

import (
	"context"
	"errors"
	"fmt"
	"github.com/stdotwork/pluxy/next/internal/manage/respond"
	"github.com/stdotwork/pluxy/next/internal/private"
	"math"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/stdotwork/pluxy/next/bounded"
	"github.com/stdotwork/pluxy/next/internal/logfile"
	"github.com/stdotwork/pluxy/next/internal/scrub"
	"github.com/stdotwork/pluxy/next/internal/server"
)

const (
	defaultLogLines = 1000
	maxLogLines     = 10000
	maxJSONLogBytes = 2 << 20
)

func (c *Core) handleLogs(m *server.Management) {
	m.Handle("GET /request-error-logs", func(w http.ResponseWriter, r *http.Request) {
		if !c.requestLogsWritten(w, r) {
			return
		}
		files, err := server.ErrorLogs(c.logs.Dir())
		if err != nil {
			respond.Error(w, http.StatusInternalServerError, "internal", err.Error())
			return
		}
		respond.JSON(w, http.StatusOK, map[string]any{"files": files})
	})
	m.Handle("GET /request-error-logs/{name}", func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		if !server.IsErrorLogName(name) {
			writeLogsError(w, fmt.Errorf("%q is not an error log's name (error-<...>.log)", name))
			return
		}
		if !c.requestLogsWritten(w, r) {
			return
		}
		c.serveLogFile(w, r, name)
	})
	m.Handle("GET /request-log-by-id/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if !server.IsTraceID(id) {
			respond.Error(w, http.StatusNotFound, "not_found", "no request log has this trace ID")
			return
		}
		if !c.requestLogsWritten(w, r) {
			return
		}
		name := server.FindRequestLog(c.logs.Dir(), id)
		if name == "" {
			respond.Error(w, http.StatusNotFound, "not_found", "no request log has this trace ID")
			return
		}
		c.serveLogFile(w, r, name)
	})
	m.Handle("GET /logs", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		var after float64
		if v := q.Get("after"); v != "" {
			var err error
			if after, err = strconv.ParseFloat(v, 64); err != nil || after < 0 || math.IsInf(after, 0) || math.IsNaN(after) {
				writeLogsError(w, fmt.Errorf("after %q must be a time in Unix seconds, such as a reply's latest-timestamp", v))
				return
			}
		}
		limit := defaultLogLines
		if v := q.Get("limit"); v != "" {
			var err error
			if limit, err = strconv.Atoi(v); err != nil || limit < 1 || limit > maxLogLines {
				writeLogsError(w, fmt.Errorf("limit %q must be a number from 1 to %d", v, maxLogLines))
				return
			}
		}
		lines, err := c.logs.Read(after, limit)
		if err != nil {
			writeLogsError(w, err)
			return
		}
		for i, l := range lines.Lines {
			lines.Lines[i] = scrub.Text(l)
		}
		respond.JSON(w, http.StatusOK, lines)
	})
	m.Handle("DELETE /logs", func(w http.ResponseWriter, r *http.Request) {
		removed, err := c.logs.Clear()
		if err != nil {
			if errors.Is(err, logfile.ErrOff) {
				writeLogsError(w, err)
				return
			}
			rotated := fmt.Sprintf("%d rotated log files deleted", removed)
			if removed == 1 {
				rotated = "1 rotated log file deleted"
			}
			msg := fmt.Sprintf("could not clear all logs (%s): %s", rotated, err)
			respond.Error(w, http.StatusInternalServerError, "internal", msg)
			return
		}
		respond.JSON(w, http.StatusOK, map[string]any{"removed": removed})
	})
}

func (c *Core) serveLogFile(w http.ResponseWriter, r *http.Request, name string) {
	path := filepath.Join(c.logs.Dir(), name)
	linfo, err := os.Lstat(path)
	if err != nil || !linfo.Mode().IsRegular() {
		respond.Error(w, http.StatusNotFound, "not_found", "no log file of that name")
		return
	}
	f, err := private.Open(path)
	if err != nil {
		respond.Error(w, http.StatusNotFound, "not_found", "no log file of that name")
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || !os.SameFile(linfo, info) {
		respond.Error(w, http.StatusNotFound, "not_found", "no log file of that name")
		return
	}
	if r.URL.Query().Get("format") == "json" {
		if info.Size() > maxJSONLogBytes {
			respond.Error(w, http.StatusRequestEntityTooLarge, "log_too_large", "JSON log content exceeds 2 MiB; use the plain download")
			return
		}
		content, err := bounded.ReadAll(f, maxJSONLogBytes)
		if errors.Is(err, bounded.ErrTooLarge) {
			respond.Error(w, http.StatusRequestEntityTooLarge, "log_too_large", "JSON log content exceeds 2 MiB; use the plain download")
			return
		}
		if err != nil {
			respond.Error(w, http.StatusInternalServerError, "internal", "could not read log content")
			return
		}
		respond.JSON(w, http.StatusOK, map[string]any{"name": name, "size": len(content), "content": string(content)})
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, "", info.ModTime(), f)
}

const loggingOffMessage = "logging to file is off: turn on observability.logs.logging-to-file (logs.to_file in the config file)"

func writeLogsError(w http.ResponseWriter, err error) {
	if errors.Is(err, logfile.ErrOff) {
		respond.Error(w, http.StatusConflict, "logging_off", loggingOffMessage)
		return
	}
	respond.Error(w, http.StatusBadRequest, "invalid_request", err.Error())
}

const requestLogsWait = 5 * time.Second

func (c *Core) requestLogsWritten(w http.ResponseWriter, r *http.Request) bool {
	ctx, cancel := context.WithTimeout(r.Context(), requestLogsWait)
	defer cancel()
	if err := c.logWriter.Wait(ctx); err != nil {
		respond.Error(w, http.StatusServiceUnavailable, "unavailable", "request logs are still being written; try again")
		return false
	}
	return true
}
