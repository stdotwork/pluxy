package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/internal/cred"
	"github.com/stdotwork/pluxy/internal/legacy"
	"github.com/stdotwork/pluxy/internal/manage/respond"
)

const maxAuthImportBody = 4 << 20

type authImported struct {
	ID        string   `json:"id"`
	Extension string   `json:"extension"`
	Ignored   []string `json:"ignored,omitempty"`
}

func (m *Management) importAuthFile(w http.ResponseWriter, r *http.Request) {
	b, ok := respond.Body(w, r, maxAuthImportBody)
	if !ok {
		return
	}
	var req struct {
		Name     string  `json:"name"`
		Content  *string `json:"content"`
		OnlyHere bool    `json:"only_here"`
	}
	if json.Unmarshal(b, &req) != nil || req.Content == nil {
		respond.Error(w, http.StatusBadRequest, "invalid_request", `send {"name": "<file name>.json", "content": "<the file's text>"}`)
		return
	}
	if !authFileName(req.Name) {
		respond.Error(w, http.StatusBadRequest, "invalid_request", "name must be a .json file name, with no folder")
		return
	}
	if len(*req.Content) > legacy.MaxAuthFile {
		respond.Error(w, http.StatusRequestEntityTooLarge, "invalid_request", "the file is "+legacy.TooLarge)
		return
	}
	cfg := m.cfg()
	files, unread := legacy.ReadAuthFile(req.Name, []byte(*req.Content), cfg.Import, time.Now())
	imported, taken, err := legacy.Import(m.creds, m.creds.Records(), files, m.creds.ConfigTaken)
	if err != nil && len(imported) == 0 {
		writeCredError(w, err)
		return
	}
	reasons := []string{}
	for _, s := range append(unread, taken...) {
		reasons = append(reasons, s.Reason)
	}
	if err != nil {
		reasons = append(reasons, err.Error())
	}
	switch {
	case len(imported) == 0 && len(taken) > 0:
		respond.Error(w, http.StatusConflict, "conflict", strings.Join(reasons, "; "))
	case len(imported) == 0:
		respond.Error(w, http.StatusBadRequest, "invalid_request", strings.Join(reasons, "; "))
	default:
		out := []authImported{}
		for _, f := range imported {
			if !req.OnlyHere {
				if _, err := m.creds.SetOnlyHere(f.Record.ID, false); err != nil && !errors.Is(err, cred.ErrNoHome) {
					reasons = append(reasons, err.Error())
				}
			}
			out = append(out, authImported{ID: f.Record.ID, Extension: f.Record.Extension, Ignored: f.Ignored})
		}
		respond.JSON(w, http.StatusOK, map[string]any{"imported": out, "skipped": reasons})
	}
}

func authFileName(name string) bool {
	return len(name) > len(".json") && len(name) <= 255 && strings.HasSuffix(strings.ToLower(name), ".json") &&
		!strings.ContainsAny(name, "/\\\x00")
}
