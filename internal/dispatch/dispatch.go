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

// Store keeps attempts on disk. Every read-modify-write holds an exclusive
// lock on a file next to the attempts file, so several Store values, in one
// process or in several, never overwrite each other's attempts.
type Store struct {
	path string
	mu   sync.Mutex
	// sending holds the references this Store is sending right now. A pending
	// attempt that is not in it was left by a worker that stopped before it
	// recorded an outcome.
	sending map[string]bool
}

// staleEvidence explains an attempt that was found pending with no send in
// progress. The reference was stored before the network call, so the provider
// may or may not have the message.
const staleEvidence = "worker stopped before recording an outcome; the provider may have the message"

// Open loads attempts from path, creating the file if it does not exist.
func Open(path string) (*Store, error) {
	if path == "" {
		return nil, errors.New("dispatch store path is empty")
	}
	store := &Store{path: path, sending: map[string]bool{}}
	err := store.locked(func() error {
		_, err := store.read()
		if errors.Is(err, os.ErrNotExist) {
			return store.write(map[string]Attempt{})
		}
		return err
	})
	if err != nil {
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
	err = s.update(func(attempts map[string]Attempt) (bool, error) {
		attempts[reference] = attempt
		return true, nil
	})
	if err != nil {
		return Attempt{}, err
	}
	return attempt, nil
}

// Send stores the attempt, then calls sender. An order that already has an
// attempt is not sent again, whatever its status.
func (s *Store) Send(order string, sender Sender) (Attempt, error) {
	if sender == nil {
		return Attempt{}, errors.New("dispatch sender is missing")
	}
	attempt, claimed, err := s.claim(order)
	if err != nil || !claimed {
		return attempt, err
	}
	defer s.release(attempt.Reference)

	status, evidence, sendErr := sender.Send(attempt.Reference, order)
	switch {
	case sendErr != nil:
		// The call may have reached the provider. The outcome stays unknown
		// and this attempt is not sent again.
		status, evidence = Unknown, sendErr.Error()
	case status != Accepted && status != Failed:
		status, evidence = Unknown, "sender returned no definite outcome"
	}
	return s.settle(attempt.Reference, status, evidence)
}

// claim finds the attempt for order or stores a new pending one, in one locked
// step, so that only one caller ever gets claimed == true for an order. A
// pending attempt that nobody here is sending is marked unknown, because its
// send may have reached the provider before the worker stopped.
func (s *Store) claim(order string) (Attempt, bool, error) {
	if order == "" {
		return Attempt{}, false, errors.New("dispatch order is empty")
	}
	reference, err := newReference()
	if err != nil {
		return Attempt{}, false, err
	}
	var result Attempt
	var claimed bool
	err = s.update(func(attempts map[string]Attempt) (bool, error) {
		for ref, attempt := range attempts {
			if attempt.Order != order {
				continue
			}
			if attempt.Status == Pending && !s.sending[ref] {
				attempt.Status = Unknown
				attempt.Evidence = staleEvidence
				attempts[ref] = attempt
				result = attempt
				return true, nil
			}
			result = attempt
			return false, nil
		}
		result = Attempt{Reference: reference, Order: order, Status: Pending}
		attempts[reference] = result
		claimed = true
		// Marked while the lock is held, so no other caller can see this
		// pending attempt as stale.
		s.sending[reference] = true
		return true, nil
	})
	if err != nil {
		if claimed {
			s.release(reference)
		}
		return Attempt{}, false, err
	}
	return result, claimed, nil
}

func (s *Store) release(reference string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.sending, reference)
}

// settle records the outcome of this Store's own send. Another worker may have
// marked the attempt unknown, or a callback may have resolved it, while the
// call was in flight; a later status already stored is kept.
func (s *Store) settle(reference string, to Status, evidence string) (Attempt, error) {
	var result Attempt
	err := s.update(func(attempts map[string]Attempt) (bool, error) {
		attempt, ok := attempts[reference]
		if !ok {
			return false, fmt.Errorf("dispatch reference %s does not exist", reference)
		}
		if !allowed(attempt.Status, to) && !(attempt.Status == Unknown && to == Unknown) {
			result = attempt
			return false, nil
		}
		attempt.Status = to
		attempt.Evidence = evidence
		attempts[reference] = attempt
		result = attempt
		return true, nil
	})
	return result, err
}

// Transition moves one attempt to an allowed status and persists it.
func (s *Store) Transition(reference string, to Status, evidence string) error {
	return s.update(func(attempts map[string]Attempt) (bool, error) {
		attempt, ok := attempts[reference]
		if !ok {
			return false, fmt.Errorf("dispatch reference %s does not exist", reference)
		}
		if !allowed(attempt.Status, to) {
			return false, fmt.Errorf("attempt %s cannot move from %s to %s", reference, attempt.Status, to)
		}
		attempt.Status = to
		attempt.Evidence = evidence
		attempts[reference] = attempt
		return true, nil
	})
}

// Resolve applies a provider status callback that carries the attempt
// reference. It follows the same transitions as Transition, with one
// addition: a delivered callback resolves a pending attempt, because delivery
// proves the provider accepted the message even when the worker never stored
// the acceptance. Like every other path here, it never sends.
func (s *Store) Resolve(reference string, to Status, evidence string) error {
	if to != Accepted && to != Delivered && to != Failed {
		return fmt.Errorf("a provider callback cannot report %q", to)
	}
	return s.update(func(attempts map[string]Attempt) (bool, error) {
		attempt, ok := attempts[reference]
		if !ok {
			return false, fmt.Errorf("dispatch reference %s does not exist", reference)
		}
		if !allowed(attempt.Status, to) && !(attempt.Status == Pending && to == Delivered) {
			return false, fmt.Errorf("attempt %s cannot move from %s to %s", reference, attempt.Status, to)
		}
		attempt.Status = to
		attempt.Evidence = evidence
		attempts[reference] = attempt
		return true, nil
	})
}

// Get returns one stored attempt.
func (s *Store) Get(reference string) (Attempt, error) {
	var result Attempt
	err := s.locked(func() error {
		attempts, err := s.read()
		if err != nil {
			return err
		}
		attempt, ok := attempts[reference]
		if !ok {
			return fmt.Errorf("dispatch reference %s does not exist", reference)
		}
		result = attempt
		return nil
	})
	return result, err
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

// locked runs fn while holding this Store's mutex and the exclusive file lock.
func (s *Store) locked(fn func() error) (err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	lock, err := os.OpenFile(s.path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := lock.Close(); err == nil {
			err = closeErr
		}
	}()
	if err := lockFile(lock); err != nil {
		return fmt.Errorf("lock dispatch store: %w", err)
	}
	defer func() {
		if unlockErr := unlockFile(lock); err == nil && unlockErr != nil {
			err = fmt.Errorf("unlock dispatch store: %w", unlockErr)
		}
	}()
	return fn()
}

// update reads the attempts, lets fn change them, and writes them back when
// fn reports a change, all under the lock.
func (s *Store) update(fn func(map[string]Attempt) (bool, error)) error {
	return s.locked(func() error {
		attempts, err := s.read()
		if err != nil {
			return err
		}
		changed, err := fn(attempts)
		if err != nil || !changed {
			return err
		}
		return s.write(attempts)
	})
}

func (s *Store) read() (map[string]Attempt, error) {
	data, err := os.ReadFile(s.path)
	if err != nil {
		return nil, err
	}
	// Every write replaces the file with at least "{}", so an empty file is
	// damage. Treating it as an empty store would forget every attempt.
	if len(data) == 0 {
		return nil, fmt.Errorf("dispatch store %s is empty", s.path)
	}
	attempts := make(map[string]Attempt)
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
