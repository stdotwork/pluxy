package host

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/stdotwork/pluxy/next/internal/private"
)

const (
	appVaultVersion    = 1
	appVaultMaxLabel   = 64
	appVaultMaxImage   = 512 << 10
	appVaultMaxBackups = 256
	appVaultMaxIntent  = 16 << 10
	appVaultKeepEnded  = 32
	appVaultIndexFile  = "index.json"
)

type appVault struct {
	id         string
	dir        string
	generation string
	needles    []string
}

type appVaultIndex struct {
	Version  int               `json:"version"`
	ID       string            `json:"id"`
	Backups  []appVaultBackup  `json:"backups"`
	Journals []appVaultJournal `json:"journals"`
	Unknown  []appVaultUnknown `json:"unknown,omitempty"`
}

type appVaultBackup struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Size    uint64 `json:"size"`
	Created uint64 `json:"created"`
}

type appVaultJournal struct {
	ID         string          `json:"id"`
	Op         string          `json:"op"`
	Generation string          `json:"generation"`
	Began      uint64          `json:"began"`
	Intent     json.RawMessage `json:"intent"`
	Outcome    string          `json:"outcome,omitempty"`
	Ended      uint64          `json:"ended,omitempty"`
	Reconciled bool            `json:"reconciled"`
}

type appVaultUnknown struct {
	ID         string `json:"id"`
	Op         string `json:"op"`
	Generation string `json:"generation"`
}

func newAppVault(id, dir, generation string, secrets, refs []string) *appVault {
	needles := make([]string, 0, len(secrets)+len(refs))
	for _, s := range secrets {
		if s != "" {
			needles = append(needles, s)
		}
	}
	for _, r := range refs {
		if r != "" {
			needles = append(needles, r)
		}
	}
	return &appVault{
		id:         id,
		dir:        dir,
		generation: generation,
		needles:    needles,
	}
}

func (v *appVault) empty() appVaultIndex {
	return appVaultIndex{
		Version:  appVaultVersion,
		ID:       v.id,
		Backups:  []appVaultBackup{},
		Journals: []appVaultJournal{},
	}
}

func (v *appVault) load(create bool) (*os.Root, appVaultIndex, error) {
	root, err := private.Dir{Path: v.dir}.OpenRoot(create)
	if err != nil {
		if !create && errors.Is(err, os.ErrNotExist) {
			return nil, v.empty(), nil
		}
		return nil, appVaultIndex{}, err
	}
	idx := v.empty()
	b, err := readRootFile(root, appVaultIndexFile)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			root.Close()
			return nil, appVaultIndex{}, err
		}
	} else {
		if err := json.Unmarshal(b, &idx); err != nil {
			root.Close()
			return nil, appVaultIndex{}, fmt.Errorf("%s's vault records are damaged: %w", v.id, err)
		}
		if idx.Version != appVaultVersion || idx.ID != v.id {
			root.Close()
			return nil, appVaultIndex{}, fmt.Errorf("%s's vault records are not its own", v.id)
		}
		if idx.Backups == nil {
			idx.Backups = []appVaultBackup{}
		}
		if idx.Journals == nil {
			idx.Journals = []appVaultJournal{}
		}
	}
	if err := sweepOrphanBackups(root, idx.Backups); err != nil {
		root.Close()
		return nil, appVaultIndex{}, err
	}
	return root, idx, nil
}

func readRootFile(root *os.Root, name string) ([]byte, error) {
	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(f)
}

func sweepOrphanBackups(root *os.Root, backups []appVaultBackup) error {
	d, err := root.Open(".")
	if err != nil {
		return err
	}
	names, err := d.Readdirnames(-1)
	d.Close()
	if err != nil {
		return err
	}
	keep := make(map[string]bool, len(backups)+1)
	keep[appVaultIndexFile] = true
	for _, b := range backups {
		keep[b.ID] = true
	}
	for _, name := range names {
		if !keep[name] {
			if err := root.Remove(name); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
	}
	return nil
}

func (v *appVault) save(root *os.Root, idx appVaultIndex) error {
	b, err := marshalFrameJSON(idx)
	if err != nil {
		return err
	}
	return private.Write(root, v.dir, "."+appVaultIndexFile+".tmp-", appVaultIndexFile, b, private.WriteOptions{})
}

func (v *appVault) describeState() ([]map[string]any, []appVaultUnknown, error) {
	root, idx, err := v.load(false)
	if err != nil {
		return nil, nil, &AppToolError{Code: "unavailable", Message: fmt.Sprintf("reading %s's vault: %v", v.id, err)}
	}
	if root != nil {
		root.Close()
	}
	journals := make([]map[string]any, 0)
	for _, j := range idx.Journals {
		if j.Outcome == "" {
			journals = append(journals, map[string]any{
				"id":         j.ID,
				"op":         j.Op,
				"generation": j.Generation,
				"began":      j.Began,
				"intent":     j.Intent,
			})
		}
	}
	unknowns := make([]appVaultUnknown, len(idx.Unknown))
	copy(unknowns, idx.Unknown)
	return journals, unknowns, nil
}

func (v *appVault) openJournalIDs() ([]string, error) {
	root, idx, err := v.load(false)
	if err != nil {
		return nil, &AppToolError{Code: "unavailable", Message: fmt.Sprintf("reading %s's vault: %v", v.id, err)}
	}
	if root != nil {
		root.Close()
	}
	var open []string
	for _, j := range idx.Journals {
		if j.Outcome == "" {
			open = append(open, j.ID)
		}
	}
	return open, nil
}

func (v *appVault) recordUnknown(u appVaultUnknown) error {
	root, idx, err := v.load(true)
	if err != nil {
		return err
	}
	defer root.Close()
	idx.Unknown = append(idx.Unknown, u)
	return v.save(root, idx)
}

func (v *appVault) clearUnknowns(delivered []appVaultUnknown) error {
	if len(delivered) == 0 {
		return nil
	}
	root, idx, err := v.load(false)
	if err != nil {
		return err
	}
	if root == nil {
		return nil
	}
	defer root.Close()
	counts := make(map[appVaultUnknown]int, len(delivered))
	for _, u := range delivered {
		counts[u]++
	}
	kept := make([]appVaultUnknown, 0, len(idx.Unknown))
	for _, u := range idx.Unknown {
		if counts[u] > 0 {
			counts[u]--
			continue
		}
		kept = append(kept, u)
	}
	idx.Unknown = kept
	return v.save(root, idx)
}

func (v *appVault) handle(activeOp string, describing bool, toldJournals []string, req map[string]json.RawMessage) (any, *AppToolError) {
	kind, _ := rawJSONString(req["op"])
	if describing && !slices.Contains([]string{"backup.get", "backup.list", "journal.end", "journal.commit"}, kind) {
		return nil, &AppToolError{
			Code:    "permission",
			Message: "in describe a tool reads its backups and ends the journals it was told of, nothing else",
		}
	}
	root, idx, err := v.load(false)
	if err != nil {
		return nil, &AppToolError{Code: "unavailable", Message: err.Error()}
	}
	defer func() {
		if root != nil {
			root.Close()
		}
	}()
	ensureRoot := func() (*os.Root, *AppToolError) {
		if root != nil {
			return root, nil
		}
		r, err := private.Dir{Path: v.dir}.OpenRoot(true)
		if err != nil {
			return nil, &AppToolError{Code: "unavailable", Message: err.Error()}
		}
		root = r
		return root, nil
	}

	switch kind {
	case "backup.put":
		label, ok := rawJSONOptionalString(req["label"])
		if !ok || utf8.RuneCountInString(label) > appVaultMaxLabel || !isPrintable(label) {
			return nil, &AppToolError{
				Code:    "invalid_request",
				Message: fmt.Sprintf("a backup's label is at most %d printable characters", appVaultMaxLabel),
			}
		}
		if v.holdsSecretString(label) {
			return nil, &AppToolError{
				Code:    "invalid_request",
				Message: "a backup's label must not hold a secret or reference",
			}
		}
		dataStr, ok := rawJSONOptionalString(req["data"])
		if !ok || strings.ContainsAny(dataStr, "\r\n") {
			return nil, &AppToolError{Code: "invalid_request", Message: "data is not base64"}
		}
		data, err := base64.StdEncoding.DecodeString(dataStr)
		if err != nil {
			return nil, &AppToolError{Code: "invalid_request", Message: "data is not base64"}
		}
		if len(data) > appVaultMaxImage {
			return nil, &AppToolError{
				Code:    "invalid_request",
				Message: fmt.Sprintf("a backup is at most %d bytes", appVaultMaxImage),
			}
		}
		if len(idx.Backups) >= appVaultMaxBackups {
			return nil, &AppToolError{
				Code:    "unavailable",
				Message: fmt.Sprintf("%s keeps %d backups already", v.id, appVaultMaxBackups),
			}
		}
		id, err := mintOpaqueID("b")
		if err != nil {
			return nil, &AppToolError{Code: "unavailable", Message: err.Error()}
		}
		b := appVaultBackup{
			ID:      id,
			Label:   label,
			Size:    uint64(len(data)),
			Created: nowMillis(),
		}
		r, aerr := ensureRoot()
		if aerr != nil {
			return nil, aerr
		}
		if err := private.Write(r, v.dir, "."+b.ID+".tmp-", b.ID, data, private.WriteOptions{}); err != nil {
			return nil, &AppToolError{Code: "unavailable", Message: err.Error()}
		}
		idx.Backups = append(idx.Backups, b)
		if err := v.save(r, idx); err != nil {
			_ = r.Remove(b.ID)
			return nil, &AppToolError{Code: "unavailable", Message: err.Error()}
		}
		return map[string]any{"backup": b.ID}, nil

	case "backup.get":
		id, aerr := opaqueField(req, "b", "backup")
		if aerr != nil {
			return nil, aerr
		}
		pos := slices.IndexFunc(idx.Backups, func(b appVaultBackup) bool { return b.ID == id })
		if pos < 0 {
			return nil, &AppToolError{Code: "not_found", Message: fmt.Sprintf("%s has no such backup", v.id)}
		}
		b := idx.Backups[pos]
		if root == nil {
			return nil, &AppToolError{Code: "not_found", Message: "that backup's data is gone"}
		}
		data, err := readRootFile(root, b.ID)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil, &AppToolError{Code: "not_found", Message: "that backup's data is gone"}
			}
			return nil, &AppToolError{Code: "unavailable", Message: err.Error()}
		}
		return map[string]any{
			"backup":  b.ID,
			"label":   b.Label,
			"size":    b.Size,
			"created": b.Created,
			"data":    base64.StdEncoding.EncodeToString(data),
		}, nil

	case "backup.list":
		list := make([]map[string]any, 0, len(idx.Backups))
		for _, b := range idx.Backups {
			list = append(list, map[string]any{
				"backup":  b.ID,
				"label":   b.Label,
				"size":    b.Size,
				"created": b.Created,
			})
		}
		return map[string]any{"backups": list}, nil

	case "backup.delete":
		id, aerr := opaqueField(req, "b", "backup")
		if aerr != nil {
			return nil, aerr
		}
		pos := slices.IndexFunc(idx.Backups, func(b appVaultBackup) bool { return b.ID == id })
		if pos < 0 {
			return nil, &AppToolError{Code: "not_found", Message: fmt.Sprintf("%s has no such backup", v.id)}
		}
		idx.Backups = slices.Delete(idx.Backups, pos, pos+1)
		r, aerr := ensureRoot()
		if aerr != nil {
			return nil, aerr
		}
		if err := v.save(r, idx); err != nil {
			return nil, &AppToolError{Code: "unavailable", Message: err.Error()}
		}
		_ = r.Remove(id)
		return map[string]any{}, nil

	case "journal.begin":
		rawIntent := req["intent"]
		decoded, compact, ok := decodeJSONObject(rawIntent)
		if !ok || len(compact) > appVaultMaxIntent {
			return nil, &AppToolError{
				Code:    "invalid_request",
				Message: fmt.Sprintf("intent is a JSON object of at most %d bytes", appVaultMaxIntent),
			}
		}
		if v.holdsSecretValue(decoded) {
			return nil, &AppToolError{
				Code:    "invalid_request",
				Message: "intent must not hold a secret or reference",
			}
		}
		if slices.ContainsFunc(idx.Journals, func(j appVaultJournal) bool { return j.Outcome == "" }) {
			return nil, &AppToolError{
				Code:    "unavailable",
				Message: fmt.Sprintf("%s has a journal still open: end it first", v.id),
			}
		}
		id, err := mintOpaqueID("j")
		if err != nil {
			return nil, &AppToolError{Code: "unavailable", Message: err.Error()}
		}
		idx.Journals = append(idx.Journals, appVaultJournal{
			ID:         id,
			Op:         activeOp,
			Generation: v.generation,
			Began:      nowMillis(),
			Intent:     compact,
		})
		r, aerr := ensureRoot()
		if aerr != nil {
			return nil, aerr
		}
		if err := v.save(r, idx); err != nil {
			return nil, &AppToolError{Code: "unavailable", Message: err.Error()}
		}
		return map[string]any{"journal": id}, nil

	case "journal.commit", "journal.end":
		id, aerr := opaqueField(req, "j", "journal")
		if aerr != nil {
			return nil, aerr
		}
		outcome := "committed"
		if kind == "journal.end" {
			o, ok := rawJSONString(req["outcome"])
			if !ok || (o != "committed" && o != "rolled_back") {
				return nil, &AppToolError{Code: "invalid_request", Message: "outcome is committed or rolled_back"}
			}
			outcome = o
		}
		pos := slices.IndexFunc(idx.Journals, func(j appVaultJournal) bool {
			if j.ID != id {
				return false
			}
			if describing {
				return slices.Contains(toldJournals, id)
			}
			return j.Generation == v.generation
		})
		if pos < 0 {
			return nil, &AppToolError{Code: "not_found", Message: fmt.Sprintf("%s has no such open journal", v.id)}
		}
		j := &idx.Journals[pos]
		if j.Outcome == outcome {
			return map[string]any{"journal": id, "outcome": outcome, "again": true}, nil
		}
		if j.Outcome != "" {
			return nil, &AppToolError{
				Code:    "invalid_request",
				Message: fmt.Sprintf("that journal ended as %s already", j.Outcome),
			}
		}
		j.Outcome = outcome
		j.Ended = nowMillis()
		j.Reconciled = describing
		idx.Journals = trimEndedJournals(idx.Journals, appVaultKeepEnded)
		r, aerr := ensureRoot()
		if aerr != nil {
			return nil, aerr
		}
		if err := v.save(r, idx); err != nil {
			return nil, &AppToolError{Code: "unavailable", Message: err.Error()}
		}
		return map[string]any{"journal": id, "outcome": outcome}, nil

	default:
		return nil, &AppToolError{
			Code:    "unsupported",
			Message: fmt.Sprintf("the vault has no operation %q", kind),
		}
	}
}

func trimEndedJournals(journals []appVaultJournal, keep int) []appVaultJournal {
	var ended []int
	for i, j := range journals {
		if j.Outcome != "" {
			ended = append(ended, i)
		}
	}
	if len(ended) <= keep {
		return journals
	}
	drop := make(map[int]bool, len(ended)-keep)
	for _, idx := range ended[:len(ended)-keep] {
		drop[idx] = true
	}
	out := make([]appVaultJournal, 0, len(journals)-len(drop))
	for i, j := range journals {
		if !drop[i] {
			out = append(out, j)
		}
	}
	return out
}

func (v *appVault) holdsSecretString(s string) bool {
	for _, needle := range v.needles {
		if strings.Contains(s, needle) {
			return true
		}
	}
	return false
}

func (v *appVault) holdsSecretValue(val any) bool {
	switch x := val.(type) {
	case string:
		return v.holdsSecretString(x)
	case json.Number:
		return v.holdsSecretString(x.String())
	case []any:
		for _, item := range x {
			if v.holdsSecretValue(item) {
				return true
			}
		}
	case map[string]any:
		for k, item := range x {
			if v.holdsSecretString(k) || v.holdsSecretValue(item) {
				return true
			}
		}
	}
	return false
}

func mintOpaqueID(prefix string) (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return prefix + "-" + hex.EncodeToString(b[:]), nil
}

func isOpaqueID(prefix, id string) bool {
	rest, ok := strings.CutPrefix(id, prefix+"-")
	if !ok || len(rest) != 32 {
		return false
	}
	for i := range len(rest) {
		c := rest[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

func opaqueField(req map[string]json.RawMessage, prefix, field string) (string, *AppToolError) {
	s, ok := rawJSONString(req[field])
	if !ok || !isOpaqueID(prefix, s) {
		return "", &AppToolError{
			Code:    "invalid_request",
			Message: fmt.Sprintf("%s is not a %s- ID", field, prefix),
		}
	}
	return s, nil
}

func isPrintable(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

func nowMillis() uint64 {
	return uint64(time.Now().UnixMilli())
}

func rawJSONString(raw json.RawMessage) (string, bool) {
	if len(raw) == 0 {
		return "", false
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", false
	}
	return s, true
}

func rawJSONOptionalString(raw json.RawMessage) (string, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return "", true
	}
	return rawJSONString(trimmed)
}

func decodeJSONObject(raw json.RawMessage) (map[string]any, json.RawMessage, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, nil, false
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()
	var obj map[string]any
	if err := dec.Decode(&obj); err != nil || obj == nil {
		return nil, nil, false
	}
	if dec.More() {
		return nil, nil, false
	}
	compact, err := marshalFrameJSON(obj)
	if err != nil {
		return nil, nil, false
	}
	return obj, json.RawMessage(compact), true
}
