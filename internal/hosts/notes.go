package hosts

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/montagoc/aylmeri/internal/safeio"
)

// Notes keeps what the user writes about hosts, in one file. It is the
// only thing about a host that is stored rather than derived.
type Notes struct {
	path string
	mu   sync.Mutex
	by   map[string][]Note
}

const (
	maxNotesPerHost = 100
	maxNoteLen      = 8000
)

// OpenNotes loads the notes file, which need not exist yet.
func OpenNotes(path string) (*Notes, error) {
	n := &Notes{path: path, by: map[string][]Note{}}
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return n, nil
	}
	if err := safeio.ReadJSON(path, 16<<20, &n.by); err != nil {
		return nil, fmt.Errorf("the host notes file %s could not be read: %w", path, err)
	}
	return n, nil
}

// All returns every note by host key.
func (n *Notes) All() map[string][]Note {
	n.mu.Lock()
	defer n.mu.Unlock()
	out := make(map[string][]Note, len(n.by))
	for k, v := range n.by {
		out[k] = append([]Note(nil), v...)
	}
	return out
}

// Add attaches a note to a host.
func (n *Notes) Add(addr, text string) error {
	key, text := Key(addr), strings.TrimSpace(text)
	switch {
	case key == "":
		return fmt.Errorf("no host was named")
	case text == "":
		return fmt.Errorf("the note is empty")
	case len(text) > maxNoteLen:
		return fmt.Errorf("a note can be at most %d characters", maxNoteLen)
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if len(n.by[key]) >= maxNotesPerHost {
		return fmt.Errorf("this host already has %d notes", maxNotesPerHost)
	}
	var b [4]byte
	_, _ = rand.Read(b[:])
	n.by[key] = append(n.by[key], Note{ID: "n" + hex.EncodeToString(b[:]), At: time.Now().UTC(), Text: text})
	return safeio.WriteJSON(n.path, n.by)
}

// Remove deletes one note.
func (n *Notes) Remove(addr, id string) error {
	key := Key(addr)
	n.mu.Lock()
	defer n.mu.Unlock()
	list := n.by[key]
	for i := range list {
		if list[i].ID == id {
			n.by[key] = append(list[:i:i], list[i+1:]...)
			if len(n.by[key]) == 0 {
				delete(n.by, key)
			}
			return safeio.WriteJSON(n.path, n.by)
		}
	}
	return fmt.Errorf("that note no longer exists")
}
