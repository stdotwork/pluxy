package core

import (
	"errors"
	"fmt"
	"github.com/stdotwork/pluxy/next/internal/manage"
	"github.com/stdotwork/pluxy/next/internal/private"
	"math"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"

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
		files, err := server.ErrorLogs(c.logs.Dir())
		if err != nil {
			manage.WriteJSON(w, http.StatusInternalServerError, map[string]any{"error": map[string]string{"code": "internal", "message": err.Error()}})
			return
		}
		manage.WriteJSON(w, http.StatusOK, map[string]any{"files": files})
	})
	m.Handle("GET /request-error-logs/{name}", func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		if !server.IsErrorLogName(name) {
			writeLogsError(w, fmt.Errorf("%q is not an error log's name (error-<...>.log)", name))
			return
		}
		c.serveLogFile(w, r, name)
	})
	m.Handle("GET /request-log-by-id/{id}", func(w http.ResponseWriter, r *http.Request) {
		name := server.FindRequestLog(c.logs.Dir(), r.PathValue("id"))
		if name == "" {
			manage.WriteJSON(w, http.StatusNotFound, map[string]any{"error": map[string]string{"code": "not_found", "message": "no request log has this trace ID"}})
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
		manage.WriteJSON(w, http.StatusOK, lines)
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
			manage.WriteJSON(w, http.StatusInternalServerError, map[string]any{"error": map[string]string{"code": "internal", "message": msg}})
			return
		}
		manage.WriteJSON(w, http.StatusOK, map[string]any{"removed": removed})
	})
}

func (c *Core) serveLogFile(w http.ResponseWriter, r *http.Request, name string) {
	path := filepath.Join(c.logs.Dir(), name)
	linfo, err := os.Lstat(path)
	if err != nil || !linfo.Mode().IsRegular() {
		manage.WriteJSON(w, http.StatusNotFound, map[string]any{"error": map[string]string{"code": "not_found", "message": "no log file of that name"}})
		return
	}
	f, err := private.Open(path)
	if err != nil {
		manage.WriteJSON(w, http.StatusNotFound, map[string]any{"error": map[string]string{"code": "not_found", "message": "no log file of that name"}})
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || !os.SameFile(linfo, info) {
		manage.WriteJSON(w, http.StatusNotFound, map[string]any{"error": map[string]string{"code": "not_found", "message": "no log file of that name"}})
		return
	}
	if r.URL.Query().Get("format") == "json" {
		if info.Size() > maxJSONLogBytes {
			manage.WriteJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": map[string]string{"code": "log_too_large", "message": "JSON log content exceeds 2 MiB; use the plain download"}})
			return
		}
		content, err := bounded.ReadAll(f, maxJSONLogBytes)
		if errors.Is(err, bounded.ErrTooLarge) {
			manage.WriteJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": map[string]string{"code": "log_too_large", "message": "JSON log content exceeds 2 MiB; use the plain download"}})
			return
		}
		if err != nil {
			manage.WriteJSON(w, http.StatusInternalServerError, map[string]any{"error": map[string]string{"code": "internal", "message": "could not read log content"}})
			return
		}
		manage.WriteJSON(w, http.StatusOK, map[string]any{"name": name, "size": len(content), "content": string(content)})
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
		manage.WriteJSON(w, http.StatusConflict, map[string]any{"error": map[string]string{"code": "logging_off", "message": loggingOffMessage}})
		return
	}
	manage.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": map[string]string{"code": "invalid_request", "message": err.Error()}})
}
