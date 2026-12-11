package link

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"slices"

	"github.com/stdotwork/pluxy/next/internal/private"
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
	file   jsonFile[devicesFile]
	broken error
	list   []storedDevice
}

func openDevices(path string) *deviceStore {
	s := &deviceStore{file: jsonFile[devicesFile]{path: path}}
	f, _, err := s.file.load()
	if err != nil {
		s.broken = fmt.Errorf("%w: %s: %v; fix it, then restart pluxy (removing it unlinks every device)", ErrBroken, path, err)
		log.Printf("error: link: %v. Until then devices cannot connect, and keep their link", s.broken)
		return s
	}
	s.list = f.Devices
	return s
}

func (s *deviceStore) put(list []storedDevice) error {
	var err error
	if len(list) == 0 {
		err = s.file.remove()
	} else {
		err = s.file.save(devicesFile{Devices: list})
	}
	if err == nil {
		s.list = list
	}
	return err
}

func (s *deviceStore) index(id string) int {
	return slices.IndexFunc(s.list, func(d storedDevice) bool { return d.ID == id })
}

func (s *deviceStore) byTokenHash(sum string) (storedDevice, bool) {
	for _, d := range s.list {
		if d.TokenSHA256 == sum {
			return d, true
		}
	}
	return storedDevice{}, false
}
