package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/stdotwork/pluxy/internal/manage/respond"
	"github.com/stdotwork/pluxy/internal/private"
	"github.com/stdotwork/pluxy/internal/server"
	"github.com/stdotwork/pluxy/internal/thismachine"
	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

type alertRules struct {
	Low      int      `json:"low"`
	Back     bool     `json:"back"`
	Login    bool     `json:"login"`
	Outage   bool     `json:"outage"`
	Offline  []string `json:"offline"`
	Spend    float64  `json:"spend"`
	Requests int      `json:"requests"`
}

type alertSettings struct {
	Revision uint64     `json:"revision"`
	Rules    alertRules `json:"rules"`
	URL      string     `json:"url"`
}

type alertStore struct {
	mu     sync.Mutex
	path   string
	saved  alertSettings
	broken bool
	failed string
	seen   map[string]string
}

func (a *alertStore) view() any {
	return map[string]any{"revision": a.saved.Revision, "rules": a.saved.Rules, "connected": a.saved.URL != "", "failure": a.failed}
}

func validHook(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" || len(raw) > 4096 {
		return false
	}
	return u.Scheme == "https" || u.Scheme == "http" && thismachine.IsLoopback(u.Hostname())
}

func sendAlert(ctx context.Context, dest, message string) error {
	if !validHook(dest) {
		return errors.New("Enter an HTTPS webhook or ntfy topic URL.")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, dest, strings.NewReader(message))
	if err != nil {
		return errors.New("Check the alert address.")
	}
	req.Header.Set("Content-Type", "text/plain; charset=utf-8")
	client := http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return errors.New("Could not reach the alert address. Check the URL and connection.")
	}
	defer res.Body.Close()
	if res.StatusCode/100 != 2 {
		return fmt.Errorf("The receiver returned HTTP %d. Check the address and its permissions.", res.StatusCode)
	}
	return nil
}

func (c *Core) handleAlerts(m *server.Management) {
	a := &c.alerts
	m.Handle("GET /alerts", func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.broken {
			respond.Error(w, 500, "internal", "Could not read alert settings.")
			return
		}
		respond.JSON(w, 200, a.view())
	})
	m.Handle("PUT /alerts", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Revision uint64     `json:"revision"`
			Rules    alertRules `json:"rules"`
			URL      *string    `json:"url"`
		}
		if !respond.ReadStrict(w, r, &req) {
			return
		}
		rules := req.Rules
		if rules.Low < 0 || rules.Low > 99 || rules.Requests < 0 || rules.Requests > 200000 || rules.Spend < 0 || rules.Spend > 1000000 {
			respond.Error(w, 400, "invalid_request", "Check the alert thresholds.")
			return
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.broken {
			respond.Error(w, 500, "internal", "Could not read alert settings.")
			return
		}
		if req.Revision != a.saved.Revision {
			respond.Error(w, 409, "conflict", "Alerts changed elsewhere. Reopen Alerts to see the new settings.")
			return
		}
		next := alertSettings{Revision: req.Revision + 1, Rules: rules, URL: a.saved.URL}
		if req.URL != nil {
			next.URL = strings.TrimSpace(*req.URL)
		}
		if next.URL != "" && !validHook(next.URL) {
			respond.Error(w, 400, "invalid_request", "Enter an HTTPS webhook or ntfy topic URL.")
			return
		}
		b, err := json.Marshal(next)
		if err != nil || private.WritePath(a.path, b, private.WriteOptions{Mode: private.FileMode}) != nil {
			respond.Error(w, 500, "internal", "Could not save alert settings.")
			return
		}
		a.saved = next
		a.failed = ""
		a.seen = c.alertConditions(next.Rules, time.Now())
		respond.JSON(w, 200, a.view())
	})
	m.Handle("POST /alerts/test", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			URL *string `json:"url"`
		}
		if !respond.ReadOptional(w, r, &req) {
			return
		}
		a.mu.Lock()
		dest := a.saved.URL
		a.mu.Unlock()
		if req.URL != nil {
			dest = strings.TrimSpace(*req.URL)
		}
		if dest == "" {
			respond.Error(w, 400, "invalid_request", "Enter an alert address first.")
			return
		}
		if err := sendAlert(r.Context(), dest, "This is a test alert from pluxy."); err != nil {
			respond.Error(w, 502, "upstream", err.Error())
			return
		}
		respond.JSON(w, 200, map[string]bool{"sent": true})
	})
}

func (c *Core) startAlerts() {
	a := &c.alerts
	a.path = filepath.Join(StateDir(c.opts.ConfigPath), "alerts.json")
	b, err := private.ReadFile(a.path)
	if !errors.Is(err, fs.ErrNotExist) && (err != nil || json.Unmarshal(b, &a.saved) != nil) {
		a.broken = true
		a.saved = alertSettings{}
		log.Print("could not read alert settings")
		return
	}
	a.seen = c.alertConditions(a.saved.Rules, time.Now())
	c.bgWG.Go(func() {
		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-c.bgCtx.Done():
				return
			case now := <-ticker.C:
				c.checkAlerts(now)
			}
		}
	})
}

func (c *Core) checkAlerts(now time.Time) {
	a := &c.alerts
	a.mu.Lock()
	cfg := a.saved
	current := c.alertConditions(cfg.Rules, now)
	changes := alertChanges(a.seen, current, cfg.Rules.Back)
	a.seen = current
	a.mu.Unlock()
	for _, change := range changes {
		if c.bgCtx.Err() != nil {
			return
		}
		c.calls.notes.add(management.Notification{Alert: true, Package: "pluxy", PackageTitle: "pluxy", Title: change, Tone: protocol.ToneWarn, At: now.UTC()}, func(n management.Notification) {
			if err := c.events.Publish(management.EventNotification, n); err != nil {
				log.Printf("alerts: %v", err)
			}
		})
		if cfg.URL == "" {
			continue
		}
		a.mu.Lock()
		same := a.saved.Revision == cfg.Revision
		a.mu.Unlock()
		if !same {
			return
		}
		err := sendAlert(c.bgCtx, cfg.URL, "pluxy · "+change)
		a.mu.Lock()
		if a.saved.Revision == cfg.Revision {
			a.failed = ""
			if err != nil {
				a.failed = err.Error()
			}
		}
		a.mu.Unlock()
	}
}
