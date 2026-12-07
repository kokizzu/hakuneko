package domain

import (
	"strings"
	"sync"
)

type titleLockEntry struct {
	mu   sync.RWMutex
	refs int
}

// titleLockSet coordinates file operations for one connector/title pair while
// allowing unrelated titles to download or be removed concurrently.
type keyedLockSet struct {
	mu    sync.Mutex
	locks map[string]*titleLockEntry
}

func (s *keyedLockSet) acquire(key string, exclusive bool) func() {
	s.mu.Lock()
	if s.locks == nil {
		s.locks = make(map[string]*titleLockEntry)
	}
	entry := s.locks[key]
	if entry == nil {
		entry = &titleLockEntry{}
		s.locks[key] = entry
	}
	entry.refs++
	s.mu.Unlock()

	if exclusive {
		entry.mu.Lock()
	} else {
		entry.mu.RLock()
	}

	var once sync.Once
	return func() {
		once.Do(func() {
			if exclusive {
				entry.mu.Unlock()
			} else {
				entry.mu.RUnlock()
			}
			s.mu.Lock()
			entry.refs--
			if entry.refs == 0 && s.locks[key] == entry {
				delete(s.locks, key)
			}
			s.mu.Unlock()
		})
	}
}

func titleOperationKey(connector, mangaID string) string {
	return strings.ToLower(strings.TrimSpace(connector)) + "\x00" + strings.TrimSpace(mangaID)
}

func (s *Scanner) lockRemovalFiles(paths []string) func() {
	unlock := make([]func(), 0, len(paths))
	for _, path := range paths {
		unlock = append(unlock, s.fileLocks.acquire(path, true))
	}
	return func() {
		for index := len(unlock) - 1; index >= 0; index-- {
			unlock[index]()
		}
	}
}
