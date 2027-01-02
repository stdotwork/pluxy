package core

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/stdotwork/pluxy/internal/jsonerr"
	"github.com/stdotwork/pluxy/internal/manage/respond"
	"github.com/stdotwork/pluxy/internal/server"
	"github.com/stdotwork/pluxy/internal/usage"
	"github.com/stdotwork/pluxy/management"
)

const (
	maxUsageBuckets  = 1440
	defaultUsagePage = 100
	maxUsagePage     = 1000
	maxImportBody    = 16 << 20
)

func (c *Core) handleUsage(m *server.Management) {
	m.Handle("GET /usage", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		f, err := c.usageFilter(q)
		if err != nil {
			writeUsageError(w, err)
			return
		}
		if len(f.ErrorCodes) > 0 {
			writeUsageError(w, errors.New("error_code filters the request list (usage/events and usage/export), not the totals"))
			return
		}
		if f.MinWait > 0 {
			writeUsageError(w, errors.New("min_wait_ms filters the request list (usage/events and usage/export), not the totals"))
			return
		}
		by := q.Get("by")
		switch by {
		case "", "model", "account", "key", "provider", "device":
		default:
			writeUsageError(w, fmt.Errorf("by %q must be model, account, key, provider or device", by))
			return
		}
		var bucket time.Duration
		var buckets int
		if v := q.Get("bucket"); v != "" {
			if bucket, err = time.ParseDuration(v); err != nil || bucket < time.Second || bucket > 24*time.Hour {
				writeUsageError(w, fmt.Errorf("bucket %q must be a duration from 1s to 24h, such as 1m", v))
				return
			}
		}
		if v := q.Get("buckets"); v != "" {
			if buckets, err = strconv.Atoi(v); err != nil || buckets < 1 || buckets > maxUsageBuckets {
				writeUsageError(w, fmt.Errorf("buckets %q must be a number from 1 to %d", v, maxUsageBuckets))
				return
			}
		}
		split := usage.Dimension(q.Get("split"))
		if split != "" && !split.Known() {
			writeUsageError(w, fmt.Errorf("split %q must be model, account, key, provider or device", split))
			return
		}
		groups := true
		if v := q.Get("groups"); v != "" {
			if groups, err = strconv.ParseBool(v); err != nil {
				writeUsageError(w, fmt.Errorf("groups %q must be true or false", v))
				return
			}
			if !groups && (by != "" || split != "") {
				writeUsageError(w, errors.New("groups=false conflicts with by or split"))
				return
			}
		}
		var flows bool
		if v := q.Get("flows"); v != "" {
			if flows, err = strconv.ParseBool(v); err != nil {
				writeUsageError(w, fmt.Errorf("flows %q must be true or false", v))
				return
			}
		}
		var clock bool
		if v := q.Get("clock"); v != "" {
			if clock, err = strconv.ParseBool(v); err != nil {
				writeUsageError(w, fmt.Errorf("clock %q must be true or false", v))
				return
			}
		}
		zone, err := usageZone(q)
		if err != nil {
			writeUsageError(w, err)
			return
		}
		basis := q.Get("day_basis")
		if basis != "" {
			if basis != "local" || zone == nil || bucket != 24*time.Hour || buckets != 0 || f.Since.IsZero() {
				writeUsageError(w, errors.New("day_basis=local requires zone, bucket=24h and since, without buckets"))
				return
			}
			last := f.Until.Add(-time.Nanosecond)
			if f.Until.IsZero() {
				last = time.Now()
			}
			date := func(t time.Time) time.Time {
				y, m, d := t.In(zone).Date()
				return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
			}
			if last.Before(f.Since) || date(last).Sub(date(f.Since)) >= maxUsageBuckets*24*time.Hour {
				writeUsageError(w, fmt.Errorf("day_basis=local requires a positive range of at most %d calendar days", maxUsageBuckets))
				return
			}
		}
		sum := c.usage.SummarizeDetail(f, bucket, buckets, usage.Detail{
			Split: split, Flows: flows, Clock: clock, Zone: zone, Calendar: basis == "local", OmitGroups: !groups,
		})
		if groups {
			c.labelUsageGroups(&sum, split)
		}
		switch by {
		case "model":
			sum.By, sum.Breakdown = by, sum.Models
		case "provider":
			sum.By, sum.Breakdown = by, sum.Providers
		case "account":
			sum.By, sum.Breakdown = by, sum.Accounts
		case "key":
			sum.By, sum.Breakdown = by, sum.Keys
		case "device":
			sum.By, sum.Breakdown = by, sum.Devices
		}
		respond.JSON(w, http.StatusOK, management.UsageReply{Enabled: c.Config().Usage.On(), Summary: sum, KeptSince: c.usage.KeptSince()})
	})
	m.Handle("GET /usage/events", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		f, err := c.usageFilter(q)
		if err != nil {
			writeUsageError(w, err)
			return
		}
		if q.Has("trace") {
			if len(q["trace"]) != 1 || !server.IsTraceID(q.Get("trace")) {
				writeUsageError(w, errors.New("trace must be one full trace ID"))
				return
			}
			f.Trace = q.Get("trace")
		}
		hasAfter := q.Has("after")
		hasBefore := q.Has("before")
		if hasAfter && hasBefore {
			writeUsageError(w, errors.New("after and before cannot be used together"))
			return
		}
		var after, before uint64
		if v := q.Get("after"); v != "" {
			if after, err = strconv.ParseUint(v, 10, 64); err != nil {
				writeUsageError(w, fmt.Errorf("after %q must be an event's seq", v))
				return
			}
		}
		if v := q.Get("before"); v != "" {
			if before, err = strconv.ParseUint(v, 10, 64); err != nil {
				writeUsageError(w, fmt.Errorf("before %q must be an event's seq", v))
				return
			}
		}
		limit := defaultUsagePage
		if v := q.Get("limit"); v != "" {
			if limit, err = strconv.Atoi(v); err != nil || limit < 1 || limit > maxUsagePage {
				writeUsageError(w, fmt.Errorf("limit %q must be a number from 1 to %d", v, maxUsagePage))
				return
			}
		}
		var page usage.Page
		if hasBefore || f.Trace != "" && !hasAfter {
			page = c.usage.EventsBefore(f, before, limit)
		} else {
			page = c.usage.Events(f, after, limit)
		}
		names, computers := c.accountNames(), c.home.Names()
		for i, e := range page.Events {
			page.Events[i].DeviceName = cmp.Or(computers[e.Device], e.DeviceName)
			if e.AccountName == "" {
				page.Events[i].AccountName = names[e.Account]
			}
		}
		respond.JSON(w, http.StatusOK, management.UsageEventsReply{Enabled: c.Config().Usage.On(), Trace: f.Trace, Page: page})
	})
	m.Handle("GET /usage/export", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		f, err := c.usageFilter(q)
		if err != nil {
			writeUsageError(w, err)
			return
		}
		switch format := q.Get("format"); format {
		case "", "jsonl":
			w.Header().Set("Content-Type", "application/x-ndjson")
			w.WriteHeader(http.StatusOK)
			if err := c.usage.Export(f, w); err != nil {
				panic(http.ErrAbortHandler)
			}
		case "json":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			if err := c.usage.ExportJSON(f, w); err != nil {
				panic(http.ErrAbortHandler)
			}
		default:
			writeUsageError(w, fmt.Errorf("format %q must be jsonl or json", format))
		}
	})
	m.Handle("POST /usage/import", func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxImportBody))
		if err != nil {
			var tooBig *http.MaxBytesError
			if errors.As(err, &tooBig) {
				respond.Error(w, http.StatusRequestEntityTooLarge, "invalid_request", fmt.Sprintf("request body is over %d MiB: send the records in smaller batches", maxImportBody>>20))
				return
			}
			respond.Error(w, http.StatusBadRequest, "invalid_request", "request body: "+err.Error())
			return
		}
		var body management.UsageImport
		if err := json.Unmarshal(raw, &body); err != nil {
			respond.Error(w, http.StatusBadRequest, "invalid_request", "request body must be {\"events\": [usage records]}: "+jsonerr.Text(err, &body))
			return
		}
		if len(body.Events) > maxUsagePage {
			respond.Error(w, http.StatusBadRequest, "invalid_request", fmt.Sprintf("at most %d records per request", maxUsagePage))
			return
		}
		res, err := c.usage.Import(body.Events)
		switch {
		case errors.Is(err, usage.ErrMemoryOnly):
			respond.Error(w, http.StatusConflict, "unsupported", err.Error())
		case errors.Is(err, usage.ErrStoreClosed):
			respond.Error(w, http.StatusServiceUnavailable, "unavailable", err.Error())
		case errors.Is(err, usage.ErrInvalidRecord):
			respond.Error(w, http.StatusBadRequest, "invalid_request", err.Error())
		case err != nil:
			respond.Error(w, http.StatusInternalServerError, "internal", err.Error())
		default:
			respond.JSON(w, http.StatusOK, res)
		}
	})
}

func (c *Core) labelUsageGroups(sum *usage.Summary, split usage.Dimension) {
	names := c.accountNames()
	for i, g := range sum.Accounts {
		sum.Accounts[i].Label = names[g.Name]
	}
	keyLabels := c.usage.KeyLabels()
	maps.Copy(keyLabels, c.Config().ClientKeyLabels)
	for i, g := range sum.Keys {
		sum.Keys[i].Label = keyLabels[g.Name]
	}
	computers := c.home.Names()
	for i, g := range sum.Devices {
		sum.Devices[i].Label = cmp.Or(computers[g.Name], g.Label)
	}
	for i, g := range sum.Split {
		switch split {
		case usage.ByAccount:
			sum.Split[i].Label = names[g.Name]
		case usage.ByKey:
			sum.Split[i].Label = keyLabels[g.Name]
		case usage.ByDevice:
			sum.Split[i].Label = cmp.Or(computers[g.Name], g.Label)
		}
	}
}

func usageZone(q url.Values) (*time.Location, error) {
	v := q.Get("zone")
	if v == "" {
		return nil, nil
	}
	zone, err := time.LoadLocation(v)
	if err != nil || v == "Local" {
		return nil, fmt.Errorf("zone %q must be a time zone such as Europe/Berlin", v)
	}
	return zone, nil
}

func usageWeekHour(q url.Values) (*usage.WeekHour, error) {
	day, hour, basis := q.Get("weekday"), q.Get("hour"), q.Get("hour_basis")
	if day == "" && hour == "" && basis == "" {
		return nil, nil
	}
	if basis != "" && basis != usage.ClockBasis {
		return nil, fmt.Errorf("hour_basis %q must be %s", basis, usage.ClockBasis)
	}
	d, dayErr := strconv.Atoi(day)
	h, hourErr := strconv.Atoi(hour)
	if dayErr != nil || hourErr != nil || d < 0 || d > 6 || h < 0 || h > 23 {
		return nil, fmt.Errorf("weekday %q and hour %q go together: a day from 0 (Sunday) to 6 and an hour from 0 to 23", day, hour)
	}
	zone, err := usageZone(q)
	return &usage.WeekHour{
		Weekday: time.Weekday(d), Hour: h, Zone: cmp.Or(zone, time.UTC),
		UTCHourStart: basis == usage.ClockBasis,
	}, err
}

func usageFilter(q url.Values) (usage.Filter, error) {
	keyID := q.Get("key_id")
	if k := q.Get("key"); k != "" {
		if keyID != "" && keyID != k {
			return usage.Filter{}, errors.New("key and key_id conflict")
		}
		keyID = k
	}
	f := usage.Filter{Model: q.Get("model"), Provider: q.Get("provider"), Account: q.Get("account"), KeyID: keyID}
	for _, p := range []struct {
		name string
		t    *time.Time
	}{{"since", &f.Since}, {"until", &f.Until}} {
		v := q.Get(p.name)
		if v == "" {
			continue
		}
		if p.name == "since" {
			if d, ok := parseSinceDuration(v); ok {
				*p.t = time.Now().Add(-d)
				continue
			}
		}
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			if p.name == "since" {
				return f, fmt.Errorf("since %q must be an RFC 3339 time or a duration such as 24h or 7d", v)
			}
			return f, fmt.Errorf("until %q must be an RFC 3339 time", v)
		}
		*p.t = t
	}
	if v := q.Get("failed"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return f, fmt.Errorf("failed %q must be true or false", v)
		}
		f.Failed = &b
	}
	for code := range strings.SplitSeq(q.Get("error_code"), ",") {
		if code != "" {
			f.ErrorCodes = append(f.ErrorCodes, code)
		}
	}
	if v := q.Get("min_wait_ms"); v != "" {
		ms, err := strconv.ParseInt(v, 10, 32)
		if err != nil || ms < 1 {
			return f, fmt.Errorf("min_wait_ms %q must be a number of milliseconds above 0", v)
		}
		f.MinWait = time.Duration(ms) * time.Millisecond
	}
	var err error
	f.WeekHour, err = usageWeekHour(q)
	return f, err
}

func (c *Core) usageFilter(q url.Values) (usage.Filter, error) {
	f, err := usageFilter(q)
	v := strings.TrimSpace(q.Get("device"))
	if err != nil || v == "" {
		return f, err
	}
	if l, err := c.home.List(); err == nil {
		for _, d := range l.Devices {
			if d.ID == v || strings.EqualFold(d.Name, v) {
				f.Device = d.ID
				return f, nil
			}
		}
	}
	if v == c.coreID || strings.EqualFold(v, c.node.Status().Name) {
		f.ThisPluxy = true
		return f, nil
	}
	f.Device = v
	return f, nil
}

func parseSinceDuration(v string) (time.Duration, bool) {
	if d, err := time.ParseDuration(v); err == nil {
		return d, d > 0
	}
	if days, ok := strings.CutSuffix(v, "d"); ok {
		n, err := strconv.ParseInt(days, 10, 64)
		if err == nil && n > 0 && n <= 100000 {
			return time.Duration(n) * 24 * time.Hour, true
		}
	}
	return 0, false
}

func writeUsageError(w http.ResponseWriter, err error) {
	respond.Error(w, http.StatusBadRequest, "invalid_request", err.Error())
}
