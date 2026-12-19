package workflow

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	_ "github.com/jackc/pgx/v5/stdlib"
)

// State is the persisted position of one workflow.
type State string

const (
	Received   State = "received"
	InProgress State = "in_progress"
	Done       State = "done"
)

// Workflow is one inbound message and the state it has reached.
type Workflow struct {
	ID    string
	State State
}

// Store keeps workflow state in Postgres.
type Store struct {
	db *sql.DB
}

// Open connects to Postgres and creates the workflow tables if needed.
func Open(ctx context.Context, databaseURL string) (*Store, error) {
	if databaseURL == "" {
		return nil, errors.New("workflow database URL is empty")
	}
	db, err := sql.Open("pgx", databaseURL)
	if err != nil {
		return nil, err
	}
	if err := db.PingContext(ctx); err != nil {
		if closeErr := db.Close(); closeErr != nil {
			return nil, closeErr
		}
		return nil, err
	}
	store := &Store{db: db}
	if err := store.migrate(ctx); err != nil {
		if closeErr := db.Close(); closeErr != nil {
			return nil, closeErr
		}
		return nil, err
	}
	return store, nil
}

func (s *Store) Close() error {
	return s.db.Close()
}

func (s *Store) migrate(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS workflows (
    id    TEXT PRIMARY KEY,
    state TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS workflow_transitions (
    seq         BIGSERIAL PRIMARY KEY,
    workflow_id TEXT NOT NULL REFERENCES workflows (id),
    from_state  TEXT,
    to_state    TEXT NOT NULL
);`)
	return err
}

// Start records a new workflow in Received. Starting the same id again leaves
// the persisted state unchanged.
func (s *Store) Start(ctx context.Context, id string) (err error) {
	if id == "" {
		return errors.New("workflow id is empty")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() {
		err = rollback(tx, err)
	}()

	var existing string
	err = tx.QueryRowContext(ctx, `SELECT state FROM workflows WHERE id = $1`, id).Scan(&existing)
	if err == nil {
		return tx.Commit()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO workflows (id, state) VALUES ($1, $2)`, id, Received); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `
INSERT INTO workflow_transitions (workflow_id, from_state, to_state)
VALUES ($1, NULL, $2)`, id, Received); err != nil {
		return err
	}
	return tx.Commit()
}

// Transition moves a workflow to the next allowed state and persists that
// transition before returning.
func (s *Store) Transition(ctx context.Context, id string, to State) (err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() {
		err = rollback(tx, err)
	}()

	var from State
	err = tx.QueryRowContext(ctx, `SELECT state FROM workflows WHERE id = $1 FOR UPDATE`, id).Scan(&from)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("workflow %s does not exist", id)
	}
	if err != nil {
		return err
	}
	if !allowed(from, to) {
		return fmt.Errorf("workflow %s cannot move from %s to %s", id, from, to)
	}
	if _, err = tx.ExecContext(ctx, `UPDATE workflows SET state = $1 WHERE id = $2`, to, id); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `
INSERT INTO workflow_transitions (workflow_id, from_state, to_state)
VALUES ($1, $2, $3)`, id, from, to); err != nil {
		return err
	}
	return tx.Commit()
}

// Get loads one workflow from Postgres.
func (s *Store) Get(ctx context.Context, id string) (Workflow, error) {
	var workflow Workflow
	err := s.db.QueryRowContext(ctx, `SELECT id, state FROM workflows WHERE id = $1`, id).Scan(&workflow.ID, &workflow.State)
	if errors.Is(err, sql.ErrNoRows) {
		return Workflow{}, fmt.Errorf("workflow %s does not exist", id)
	}
	return workflow, err
}

// Unfinished returns every workflow that has not reached Done, so a restart
// can resume each one where it stopped.
func (s *Store) Unfinished(ctx context.Context) ([]Workflow, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, state FROM workflows WHERE state <> $1 ORDER BY id`, Done)
	if err != nil {
		return nil, err
	}
	var workflows []Workflow
	for rows.Next() {
		var workflow Workflow
		if err := rows.Scan(&workflow.ID, &workflow.State); err != nil {
			if closeErr := rows.Close(); closeErr != nil {
				return nil, closeErr
			}
			return nil, err
		}
		workflows = append(workflows, workflow)
	}
	if err := rows.Err(); err != nil {
		if closeErr := rows.Close(); closeErr != nil {
			return nil, closeErr
		}
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	return workflows, nil
}

// Transitions returns the persisted transitions for one workflow, oldest first.
func (s *Store) Transitions(ctx context.Context, id string) ([]State, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT to_state FROM workflow_transitions WHERE workflow_id = $1 ORDER BY seq`, id)
	if err != nil {
		return nil, err
	}
	var states []State
	for rows.Next() {
		var state State
		if err := rows.Scan(&state); err != nil {
			if closeErr := rows.Close(); closeErr != nil {
				return nil, closeErr
			}
			return nil, err
		}
		states = append(states, state)
	}
	if err := rows.Err(); err != nil {
		if closeErr := rows.Close(); closeErr != nil {
			return nil, closeErr
		}
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	return states, nil
}

func rollback(tx *sql.Tx, err error) error {
	rb := tx.Rollback()
	if err != nil {
		if rb != nil && !errors.Is(rb, sql.ErrTxDone) {
			return rb
		}
		return err
	}
	if rb != nil && !errors.Is(rb, sql.ErrTxDone) {
		return rb
	}
	return nil
}

func allowed(from, to State) bool {
	switch from {
	case Received:
		return to == InProgress
	case InProgress:
		return to == Done
	default:
		return false
	}
}
