package link

import (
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
		err = json.Unmarshal(b, &v)
	}
	if err != nil {
		var zero T
		return zero, false, err
	}
	return v, true, nil
}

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
	broken    error
	list      []storedDevice
	openUntil time.Time
	codes     []storedCode
}

func openDevices(path string) *deviceStore {
	s := &deviceStore{file: jsonFile[devicesFile]{path: path}, copy: jsonFile[devicesFile]{path: strings.TrimSuffix(path, ".json") + "-copy.json"}}
	f, found, err := s.file.load()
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
	s.list, s.openUntil, s.codes = f.Devices, f.OpenUntil, f.Codes
	if fromOlderPluxy {
		if err := s.write(f); err != nil {
			log.Printf("error: %v", err)
		}
	}
	return s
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
	if len(f.Devices) == 0 && f.OpenUntil.IsZero() && !slices.ContainsFunc(f.Codes, storedCode.good) {
		return errors.Join(s.file.remove(), s.copy.remove())
	}
	f.Whole = true
	if err := s.copy.save(f); err != nil {
		return err
	}
	return s.file.save(f)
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
