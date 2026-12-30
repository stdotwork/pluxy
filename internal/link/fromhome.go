package link

import (
	"context"
	"log"
)

type homeCopy[T any] struct {
	HomeID    string `json:"home_id"`
	LeaseLink string `json:"lease_link,omitempty"`
	Value     T      `json:"value"`
}

type keptCopy[T any] struct {
	file   jsonFile[homeCopy[T]]
	what   string
	value  T
	empty  T
	equal  func(a, b T) bool
	check  func(T) T
	reject func(T) error
	on     func(T)
}

func (k *keptCopy[T]) load(homeID, leaseLink string) {
	f, found, err := k.file.load()
	switch {
	case err != nil:
		log.Printf("error: link: %s cannot be read, so your home's %s apply here only once it connects again: %v", k.file.path, k.what, err)
	case !found:
		return
	case homeID != "" && f.HomeID == homeID && f.LeaseLink == leaseLink:
		if k.reject != nil {
			if err := k.reject(f.Value); err != nil {
				log.Printf("error: link: your home's %s this pluxy kept do not check, so they are not applied: %v", k.what, err)
				return
			}
		}
		k.value = k.check(f.Value)
		return
	}
	if err := k.file.remove(); err != nil {
		log.Printf("error: %v", err)
	}
}

func (k *keptCopy[T]) set(homeID, leaseLink string, v T) (accepted bool) {
	if k.reject != nil {
		if err := k.reject(v); err != nil {
			log.Printf("error: link: your home's %s do not check, so this pluxy keeps the ones it had: %v", k.what, err)
			return false
		}
	}
	v = k.check(v)
	if k.equal(k.value, v) {
		return true
	}
	if err := k.file.save(homeCopy[T]{HomeID: homeID, LeaseLink: leaseLink, Value: v}); err != nil {
		log.Printf("error: link: your home's %s apply until this pluxy stops, but not after a restart while your home is away: %v", k.what, err)
	}
	k.value = v
	if k.on != nil {
		k.on(v)
	}
	return true
}

func (k *keptCopy[T]) drop() {
	if err := k.file.remove(); err != nil {
		log.Printf("error: %v", err)
	}
	if k.equal(k.value, k.empty) {
		return
	}
	k.value = k.empty
	if k.on != nil {
		k.on(k.value)
	}
}

type sharedCopy[T any] struct {
	value T
	set   bool
	rev   uint64
	equal func(a, b T) bool
}

func (s *sharedCopy[T]) share(v T) bool {
	if s.set && s.equal(s.value, v) {
		return false
	}
	s.value, s.set = v, true
	s.rev++
	return true
}

func (h *Home) share(change func() bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !change() {
		return
	}
	for _, c := range h.conns {
		c.poke()
	}
}

func sendCopy[T any](ctx context.Context, h *Home, c *homeConn, s *sharedCopy[T], sent *uint64, message func(T) any) error {
	h.mu.Lock()
	v, set, rev := s.value, s.set, s.rev
	h.mu.Unlock()
	if !set || rev == *sent {
		return nil
	}
	if err := c.send(ctx, message(v)); err != nil {
		return err
	}
	*sent = rev
	return nil
}
