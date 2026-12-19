package dispatch

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// Status is the observable state of one outbound attempt.
type Status string

const (
	Pending   Status = "pending"
	Accepted  Status = "accepted"
	Delivered Status = "delivered"
	Failed    Status = "failed"
	Unknown   Status = "unknown"
)

// Attempt is one outbound send and the reference stored before the network call.
type Attempt struct {
	Reference string `json:"reference"`
	Order     string `json:"order"`
	Status    Status `json:"status"`
	Evidence  string `json:"evidence"`
}

// Sender performs the network call. Dispatch stores the attempt before calling it.
type Sender interface {
	Send(reference, order string) (Status, string, error)
}

// Store keeps attempts on disk.
type Store struct {
	path string
	mu   sync.Mutex
}

// Open loads attempts from path, creating the file if it does not exist.
func Open(path string) (*Store, error) {
	if path == "" {
		return nil, errors.New("dispatch store path is empty")
	}
	store := &Store{path: path}
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		if err := store.write(map[string]Attempt{}); err != nil {
			return nil, err
		}
		return store, nil
	} else if err != nil {
		return nil, err
	}
	if _, err := store.read(); err != nil {
		return nil, err
	}
	return store, nil
}

// Begin stores a pending attempt and its reference. It does not call the network.
func (s *Store) Begin(order string) (Attempt, error) {
	if order == "" {
		return Attempt{}, errors.New("dispatch order is empty")
	}
	reference, err := newReference()
	if err != nil {
		return Attempt{}, err
	}
	attempt := Attempt{Reference: reference, Order: order, Status: Pending}

	s.mu.Lock()
	defer s.mu.Unlock()
	attempts, err := s.read()
	if err != nil {
		return Attempt{}, err
	}
	attempts[reference] = attempt
	if err := s.write(attempts); err != nil {
		return Attempt{}, err
	}
	return attempt, nil
}

// Send stores the attempt, then calls sender. An attempt that is no longer
// pending is not sent again.
func (s *Store) Send(order string, sender Sender) (Attempt, error) {
	if sender == nil {
		return Attempt{}, errors.New("dispatch sender is missing")
	}
	if existing, ok, err := s.byOrder(order); err != nil {
		return Attempt{}, err
	} else if ok {
		// A stored attempt is not sent again, including one whose outcome is unknown.
		return existing, nil
	}
	attempt, err := s.Begin(order)
	if err != nil {
		return Attempt{}, err
	}
	status, evidence, sendErr := sender.Send(attempt.Reference, order)
	if sendErr != nil {
		// The call may have reached the provider. The outcome stays unknown
		// and this attempt is not sent again.
		if err := s.Transition(attempt.Reference, Unknown, sendErr.Error()); err != nil {
			return Attempt{}, err
		}
		return s.Get(attempt.Reference)
	}
	if status != Accepted && status != Failed {
		if err := s.Transition(attempt.Reference, Unknown, "sender returned no definite outcome"); err != nil {
			return Attempt{}, err
		}
		return s.Get(attempt.Reference)
	}
	if err := s.Transition(attempt.Reference, status, evidence); err != nil {
		return Attempt{}, err
	}
	return s.Get(attempt.Reference)
}

// Transition moves one attempt to an allowed status and persists it.
func (s *Store) Transition(reference string, to Status, evidence string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	attempts, err := s.read()
	if err != nil {
		return err
	}
	attempt, ok := attempts[reference]
	if !ok {
		return fmt.Errorf("dispatch reference %s does not exist", reference)
	}
	if !allowed(attempt.Status, to) {
		return fmt.Errorf("attempt %s cannot move from %s to %s", reference, attempt.Status, to)
	}
	attempt.Status = to
	attempt.Evidence = evidence
	attempts[reference] = attempt
	return s.write(attempts)
}

// Get returns one stored attempt.
func (s *Store) Get(reference string) (Attempt, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	attempts, err := s.read()
	if err != nil {
		return Attempt{}, err
	}
	attempt, ok := attempts[reference]
	if !ok {
		return Attempt{}, fmt.Errorf("dispatch reference %s does not exist", reference)
	}
	return attempt, nil
}

func allowed(from, to Status) bool {
	switch from {
	case Pending:
		return to == Accepted || to == Failed || to == Unknown
	case Accepted:
		return to == Delivered || to == Failed || to == Unknown
	case Unknown:
		// Unknown stays visible. A later definite outcome may resolve it.
		// Nothing here sends the attempt again.
		return to == Delivered || to == Failed || to == Accepted
	default:
		return false
	}
}

func newReference() (string, error) {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf[:]), nil
}

func (s *Store) byOrder(order string) (Attempt, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	attempts, err := s.read()
	if err != nil {
		return Attempt{}, false, err
	}
	for _, attempt := range attempts {
		if attempt.Order == order {
			return attempt, true, nil
		}
	}
	return Attempt{}, false, nil
}

func (s *Store) read() (map[string]Attempt, error) {
	data, err := os.ReadFile(s.path)
	if err != nil {
		return nil, err
	}
	attempts := make(map[string]Attempt)
	if len(data) == 0 {
		return attempts, nil
	}
	if err := json.Unmarshal(data, &attempts); err != nil {
		return nil, err
	}
	return attempts, nil
}

func (s *Store) write(attempts map[string]Attempt) error {
	data, err := json.MarshalIndent(attempts, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(s.path)
	tmp, err := os.CreateTemp(dir, "dispatch-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		if closeErr := tmp.Close(); closeErr != nil {
			return closeErr
		}
		if removeErr := os.Remove(tmpName); removeErr != nil {
			return removeErr
		}
		return err
	}
	if err := tmp.Sync(); err != nil {
		if closeErr := tmp.Close(); closeErr != nil {
			return closeErr
		}
		if removeErr := os.Remove(tmpName); removeErr != nil {
			return removeErr
		}
		return err
	}
	if err := tmp.Close(); err != nil {
		if removeErr := os.Remove(tmpName); removeErr != nil {
			return removeErr
		}
		return err
	}
	if err := os.Rename(tmpName, s.path); err != nil {
		if removeErr := os.Remove(tmpName); removeErr != nil {
			return removeErr
		}
		return err
	}
	return nil
}
