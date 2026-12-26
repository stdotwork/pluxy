package link

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/internal/private"
)

type jsonFile[T any] struct{ path string }

func (f jsonFile[T]) load() (T, bool, error) {
	var v T
	b, err := private.ReadFile(f.path)
	if errors.Is(err, os.ErrNotExist) {
		return v, false, nil
	}
	if err == nil {
		if jerr := json.Unmarshal(b, &v); jerr != nil {
			err = fmt.Errorf("%w: %v", errDamaged, jerr)
		}
	}
	if err != nil {
		var zero T
		return zero, false, err
	}
	return v, true, nil
}

var errDamaged = errors.New("the file is damaged")

func copyPath(path string) string { return strings.TrimSuffix(path, ".json") + "-copy.json" }

func (f jsonFile[T]) save(v T) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	if err := private.WritePath(f.path, append(b, '\n'), private.WriteOptions{}); err != nil {
		return fmt.Errorf("link: saving %s: %w", f.path, err)
	}
	return nil
}

func (f jsonFile[T]) remove() error {
	if err := os.Remove(f.path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("link: removing %s: %w", f.path, err)
	}
	return nil
}

type deviceStore struct {
	file      jsonFile[devicesFile]
	copy      jsonFile[devicesFile]
	copied    []byte
	broken    error
	restored  string
	list      []storedDevice
	openUntil time.Time
	codes     []storedCode
	lostAt    time.Time
}

const lostFor = 14 * 24 * time.Hour

func openDevices(path string) *deviceStore {
	s := &deviceStore{file: jsonFile[devicesFile]{path: path}, copy: jsonFile[devicesFile]{path: copyPath(path)}}
	f, found, err := loadDevices(s.file)
	if errors.Is(err, errDamaged) {
		if before, ok, copyErr := loadDevices(s.copy); copyErr == nil && ok && before.Whole {
			return s.startFromCopy(before, err)
		}
		return s.startAnew(err)
	}
	if err != nil {
		return s.cannotRead(path, err, "removing it unlinks every device")
	}
	fromOlderPluxy := found && !f.Whole
	if fromOlderPluxy {
		before, _, err := s.copy.load()
		if err != nil {
			return s.cannotRead(s.copy.path, err, "removing it lets every device have every account, also those limited to chosen ones")
		}
		f = f.withDroppedFrom(before)
	}
	s.list, s.openUntil, s.codes, s.lostAt = f.Devices, f.OpenUntil, f.Codes, f.LostAt
	if fromOlderPluxy {
		if err := s.write(f); err != nil {
			log.Printf("error: %v", err)
		}
	} else if found {
		if err := s.saveCopy(f.essentials()); err != nil {
			log.Printf("error: the copy of the list of linked devices is not written: %v", err)
		}
	} else if err := s.copy.remove(); err != nil {
		log.Printf("error: %v", err)
	}
	return s
}

func (s *deviceStore) startFromCopy(f devicesFile, damage error) *deviceStore {
	s.list, s.openUntil, s.codes, s.lostAt = f.Devices, f.OpenUntil, f.Codes, f.LostAt
	if err := s.write(f); err != nil {
		log.Printf("error: %v", err)
	}
	s.restored = fmt.Sprintf("The list of linked devices was damaged, so pluxy put it back from its copy. All %d are still linked, with the accounts each may use; when each was last seen starts over", len(f.Devices))
	if len(f.Devices) == 1 {
		s.restored = "The list of linked devices was damaged, so pluxy put it back from its copy. The device is still linked, with the accounts it may use; when it was last seen starts over"
	}
	log.Printf("link: %s: %v. %s", s.file.path, damage, s.restored)
	return s
}

func (s *deviceStore) startAnew(damage error) *deviceStore {
	aside := damagedPath(s.file.path)
	b, err := private.ReadFile(s.file.path)
	if err == nil {
		err = private.WritePath(aside, b, private.WriteOptions{})
	}
	if err != nil {
		return s.cannotRead(s.file.path, fmt.Errorf("%w, and it cannot be kept aside: %v", damage, err), "removing it unlinks every device")
	}
	s.lostAt = time.Now().UTC().Truncate(time.Second)
	if err := s.write(devicesFile{}); err != nil {
		log.Printf("error: %v", err)
	}
	log.Printf("link: %s: %v. %s", s.file.path, damage, s.lostNotice(s.lostAt))
	return s
}

func (s *deviceStore) lost(now time.Time) bool {
	return !s.lostAt.IsZero() && now.Sub(s.lostAt) < lostFor
}

func (s *deviceStore) lostNotice(now time.Time) string {
	if !s.lost(now) {
		return ""
	}
	return fmt.Sprintf("The list of linked devices was damaged on or before %s and had no good copy, so pluxy started a new one and kept the old file as %s. Devices linked before that cannot connect until you link them again: on each, run pluxy unlink, then link it as you would a new one",
		s.lostAt.Local().Format(time.DateOnly), damagedPath(s.file.path))
}

func damagedPath(path string) string { return strings.TrimSuffix(path, ".json") + "-damaged.json" }

func loadDevices(file jsonFile[devicesFile]) (devicesFile, bool, error) {
	f, found, err := file.load()
	if err != nil || !found {
		return f, found, err
	}
	if f.Devices == nil && !f.Whole && f.OpenUntil.IsZero() && f.Codes == nil {
		return devicesFile{}, false, fmt.Errorf("%w: it holds no list of devices", errDamaged)
	}
	for _, d := range f.Devices {
		if d.ID == "" || d.TokenSHA256 == "" {
			return devicesFile{}, false, fmt.Errorf("%w: a device in it has no ID or token", errDamaged)
		}
	}
	return f, true, nil
}

func (s *deviceStore) cannotRead(path string, err error, removing string) *deviceStore {
	s.broken = fmt.Errorf("%w: %s: %v; fix it, then restart pluxy (%s)", ErrBroken, path, err, removing)
	log.Printf("error: link: %v. Until then devices cannot connect, and keep their link", s.broken)
	return s
}

func (f devicesFile) withDroppedFrom(before devicesFile) devicesFile {
	f.Devices = slices.Clone(f.Devices)
	for i := range f.Devices {
		d := &f.Devices[i]
		j := slices.IndexFunc(before.Devices, func(b storedDevice) bool { return b.ID == d.ID })
		if j < 0 {
			continue
		}
		b := before.Devices[j]
		if d.ClientKeyIDs == nil {
			d.ClientKeyIDs = b.ClientKeyIDs
		}
		if d.LimitedTo == nil {
			d.LimitedTo = b.LimitedTo
		}
		if b.Renamed && !d.Renamed {
			d.Name, d.Renamed = b.Name, true
		}
		if d.TokenSHA256 == b.TokenSHA256 {
			d.Code = cmp.Or(d.Code, b.Code)
		}
	}
	if f.Codes == nil {
		f.Codes = before.Codes
	}
	return f
}

func (s *deviceStore) keep(f devicesFile) error {
	err := s.write(f)
	if err == nil {
		s.list, s.openUntil, s.codes = f.Devices, f.OpenUntil, f.Codes
	}
	return err
}

func (s *deviceStore) takeRequestsUntil(until time.Time) {
	if s.broken != nil || s.openUntil.Equal(until) {
		return
	}
	s.openUntil = until
	if err := s.write(devicesFile{Devices: s.list, OpenUntil: until, Codes: s.codes}); err != nil {
		log.Printf("error: until when this pluxy takes link requests is not kept for a restart: %v", err)
	}
}

func (s *deviceStore) write(f devicesFile) error {
	if s.broken != nil {
		return s.broken
	}
	if s.lost(time.Now()) {
		f.LostAt = s.lostAt
	}
	if len(f.Devices) == 0 && f.LostAt.IsZero() && f.OpenUntil.IsZero() && !slices.ContainsFunc(f.Codes, storedCode.good) {
		s.copied = nil
		return errors.Join(s.file.remove(), s.copy.remove())
	}
	if err := s.saveCopy(f.essentials()); err != nil {
		return err
	}
	f.Whole = true
	return s.file.save(f)
}

func (s *deviceStore) saveCopy(f devicesFile) error {
	b, err := json.Marshal(f)
	if err != nil || bytes.Equal(b, s.copied) {
		return err
	}
	if len(f.Devices) == 0 && len(f.Codes) == 0 && f.LostAt.IsZero() {
		err = s.copy.remove()
	} else {
		err = s.copy.save(f)
	}
	if err == nil {
		s.copied = b
	}
	return err
}

func (f devicesFile) essentials() devicesFile {
	out := devicesFile{Whole: true, Codes: f.Codes, LostAt: f.LostAt}
	for _, d := range f.Devices {
		d.LastSeen, d.Address, d.Version, d.UsageSeq, d.Missing, d.MissingAt = nil, "", "", 0, nil, nil
		out.Devices = append(out.Devices, d)
	}
	return out
}

func (s *deviceStore) without(id string) []storedDevice {
	return slices.DeleteFunc(slices.Clone(s.list), func(d storedDevice) bool { return d.ID == id })
}

func (s *deviceStore) index(id string) int {
	return slices.IndexFunc(s.list, func(d storedDevice) bool { return d.ID == id })
}

func (s *deviceStore) limitOf(id string) *[]string {
	if i := s.index(id); i >= 0 {
		return s.list[i].LimitedTo
	}
	return nil
}

func (s *deviceStore) byTokenHash(sum string) (storedDevice, bool) {
	for _, d := range s.list {
		if d.TokenSHA256 == sum {
			return d, true
		}
	}
	return storedDevice{}, false
}
