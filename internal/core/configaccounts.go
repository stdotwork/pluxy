package core

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/stdotwork/pluxy/internal/configdoc"
	"github.com/stdotwork/pluxy/internal/server"
)

func (c *Core) configAccountsFileOnly() string {
	if c.isYAML() {
		return "pluxy runs on a config.yaml, whose accounts are CLIProxyAPI's key entries, so they change only in config.yaml"
	}
	return ""
}

func (c *Core) editConfigAccount(w http.ResponseWriter, read *server.Config, id string, fields map[string]json.RawMessage) *server.Config {
	committed, err := c.writeConfigSnapshot("", "changed account "+id, func(cur []byte) ([]byte, error) {
		snap := c.cur.Load()
		if snap != nil && snap.Config != read {
			return nil, &editError{http.StatusConflict, "conflict", "the config changed while this edit was being made; try again in a moment"}
		}
		if snap != nil && snap.hash != fileHash(cur) {
			return nil, c.unloaded(http.StatusConflict, fileHash(cur), "try again in a moment")
		}
		d, err := configdoc.Parse(cur, c.isYAML())
		if err != nil {
			return nil, err
		}
		if err := d.SetAccount(id, fields); err != nil {
			switch {
			case errors.Is(err, configdoc.ErrYAMLConflict):
				return nil, &editError{http.StatusConflict, "conflict", strings.TrimPrefix(err.Error(), configdoc.ErrYAMLConflict.Error()+": ")}
			case errors.Is(err, configdoc.ErrNoAccount):
				return nil, &editError{http.StatusConflict, "conflict", "the config file no longer holds this account; read the accounts again"}
			}
			return nil, &editError{http.StatusBadRequest, "invalid_request", err.Error()}
		}
		return d.Bytes()
	})
	if err != nil {
		c.writeChangeError(w, err)
		return nil
	}
	return committed
}
