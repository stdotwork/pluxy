package server

import (
	"fmt"
	"strings"

	"github.com/stdotwork/pluxy/next/internal/toolenv"
)

type ToolsConfig struct {
	Env map[string]string `json:"env,omitempty"`
}

func (t *ToolsConfig) prepare() error {
	for name, value := range t.Env {
		if err := toolenv.Check(name, value); err != nil {
			return fmt.Errorf("config: tools.env: %w", err)
		}
		t.Env[name] = strings.TrimSpace(value)
	}
	return nil
}
