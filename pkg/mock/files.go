package mock

import (
	"crypto/rand"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

// FileStore keeps multipart-uploaded media bytes in memory keyed by
// generated file_id, so telegym-proxy can fetch them later when forwarding to
// real Telegram. Bounded by maxBytes with FIFO eviction - first-in,
// first-out is enough for the real-user mode use case (low traffic,
// human-paced) and avoids the bookkeeping of LRU.
type FileStore struct {
	mu        sync.Mutex
	files     map[string]*storedFile
	order     []string // insertion order, oldest first
	totalSize int64
	maxBytes  int64 // immutable after server initialization
	idSeed    atomic.Int64
	run       string // immutable; keeps voice file_ids unique across mock runs
}

type storedFile struct {
	ID          string
	Kind        string // "photo" | "voice" | "video" | "animation" | "sticker"
	ContentType string
	Filename    string
	Bytes       []byte
	StoredAt    time.Time
}

const defaultMaxFileBytes = 100 * 1024 * 1024 // 100 MB

func NewFileStore() *FileStore {
	return &FileStore{
		files:    map[string]*storedFile{},
		maxBytes: defaultMaxFileBytes,
		run:      rand.Text(),
	}
}

// Put stores bytes and returns a deterministic-looking file_id. Evicts
// oldest entries until total size fits under maxBytes.
func (s *FileStore) Put(kind, contentType, filename string, b []byte) string {
	id := fmt.Sprintf("MOCK_%s_%d", kind, s.idSeed.Add(1))
	if kind == "voice" {
		// A bot that persisted a voice file_id from an earlier run must
		// not match an unrelated upload of this run.
		id += "_" + s.run
	}
	f := &storedFile{
		ID:          id,
		Kind:        kind,
		ContentType: contentType,
		Filename:    filename,
		Bytes:       b,
		StoredAt:    time.Now(),
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	s.files[id] = f
	s.order = append(s.order, id)
	s.totalSize += int64(len(b))

	for s.totalSize > s.maxBytes && len(s.order) > 0 {
		evictID := s.order[0]
		s.order = s.order[1:]
		if evicted, ok := s.files[evictID]; ok {
			s.totalSize -= int64(len(evicted.Bytes))
			delete(s.files, evictID)
		}
	}
	return id
}

// Get returns the file if present.
func (s *FileStore) Get(id string) (*storedFile, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, ok := s.files[id]
	return f, ok
}

func (s *FileStore) delete(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	f, ok := s.files[id]
	if !ok {
		return false
	}
	delete(s.files, id)
	s.totalSize -= int64(len(f.Bytes))
	index := slices.Index(s.order, id)
	s.order = slices.Delete(s.order, index, index+1)
	return true
}

// clear releases all retained uploads without resetting capacity or file IDs.
func (s *FileStore) clear() (int, int64) {
	s.mu.Lock()
	defer s.mu.Unlock()

	count, bytes := len(s.files), s.totalSize
	s.files = make(map[string]*storedFile)
	s.order = nil
	s.totalSize = 0
	return count, bytes
}

// Stats reports current usage; used by /debug/files (no-arg) for visibility.
func (s *FileStore) Stats() (count int, bytes int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.files), s.totalSize
}
