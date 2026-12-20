package transfer

import (
	"fmt"
	"log/slog"
	"sync"
	"time"
)

// Queue manages active, queued, paused, completed, and failed transfers with bounded concurrency.
type Queue struct {
	maxConcurrent int
	logger        *slog.Logger

	mu        sync.RWMutex
	transfers map[string]*Transfer
	order     []string
}

// NewQueue creates a Queue with maxConcurrent (default 2).
func NewQueue(maxConcurrent int, logger *slog.Logger) *Queue {
	if maxConcurrent <= 0 {
		maxConcurrent = 2
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Queue{
		maxConcurrent: maxConcurrent,
		logger:        logger.With("component", "transfer.queue"),
		transfers:     make(map[string]*Transfer),
	}
}

// Add inserts a transfer into the queue.
func (q *Queue) Add(t *Transfer) error {
	if t == nil || t.ID == "" {
		return fmt.Errorf("invalid transfer")
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if _, exists := q.transfers[t.ID]; exists {
		return fmt.Errorf("transfer %s already exists", t.ID)
	}
	q.transfers[t.ID] = clone(t)
	q.order = append(q.order, t.ID)
	return nil
}

// Upsert replaces a transfer snapshot while preserving its queue position.
func (q *Queue) Upsert(t *Transfer) error {
	if t == nil || t.ID == "" {
		return fmt.Errorf("invalid transfer")
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if _, exists := q.transfers[t.ID]; !exists {
		q.order = append(q.order, t.ID)
	}
	q.transfers[t.ID] = clone(t)
	return nil
}

// Promote replaces a transfer with its final form unless it was cancelled meanwhile.
// It reports whether the replacement happened; the check and the write are atomic, so a
// cancel can never be overwritten.
func (q *Queue) Promote(t *Transfer) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	cur, ok := q.transfers[t.ID]
	if !ok || cur.State == StateCancelled {
		return false
	}
	q.transfers[t.ID] = clone(t)
	return true
}

// Clear forgets every transfer (used to simulate a fresh process in tests).
func (q *Queue) Clear() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.transfers = make(map[string]*Transfer)
	q.order = nil
}

// RemoveFinished forgets the given transfers, but only those that are over
// (completed, failed or cancelled), so a running or resumable one is never dropped.
func (q *Queue) RemoveFinished(ids []string) {
	if len(ids) == 0 {
		return
	}
	drop := make(map[string]struct{}, len(ids))
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, id := range ids {
		if t, ok := q.transfers[id]; ok {
			switch t.State {
			case StateCompleted, StateFailed, StateCancelled:
				delete(q.transfers, id)
				drop[id] = struct{}{}
			}
		}
	}
	kept := q.order[:0]
	for _, id := range q.order {
		if _, gone := drop[id]; !gone {
			kept = append(kept, id)
		}
	}
	q.order = kept
}

// Get returns a transfer by ID.
func (q *Queue) Get(id string) (*Transfer, bool) {
	q.mu.RLock()
	defer q.mu.RUnlock()
	t, ok := q.transfers[id]
	if !ok {
		return nil, false
	}
	return clone(t), true
}

// State returns a transfer's current state, read under the queue lock.
func (q *Queue) State(id string) (TransferState, bool) {
	q.mu.RLock()
	defer q.mu.RUnlock()
	t, ok := q.transfers[id]
	if !ok {
		return "", false
	}
	return t.State, true
}

// GetAll returns all transfers in insertion order (newest first).
func (q *Queue) GetAll() []*Transfer {
	q.mu.RLock()
	defer q.mu.RUnlock()
	out := make([]*Transfer, 0, len(q.order))
	for i := len(q.order) - 1; i >= 0; i-- {
		if t, ok := q.transfers[q.order[i]]; ok {
			out = append(out, clone(t))
		}
	}
	return out
}

// GetActive returns transfers in active or queued state.
func (q *Queue) GetActive() []*Transfer {
	q.mu.RLock()
	defer q.mu.RUnlock()
	var out []*Transfer
	for i := len(q.order) - 1; i >= 0; i-- {
		if t, ok := q.transfers[q.order[i]]; ok {
			if t.State == StateActive || t.State == StateQueued {
				out = append(out, clone(t))
			}
		}
	}
	return out
}

// ActiveCount returns the number of currently active transfers.
func (q *Queue) ActiveCount() int {
	q.mu.RLock()
	defer q.mu.RUnlock()
	count := 0
	for _, t := range q.transfers {
		if t.State == StateActive {
			count++
		}
	}
	return count
}

// UpdateState updates the state and optional error message of a transfer.
func (q *Queue) UpdateState(id string, state TransferState, errMsg string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	t, ok := q.transfers[id]
	if !ok {
		return fmt.Errorf("transfer %s not found", id)
	}
	t.State = state
	t.ErrorMessage = errMsg
	if state == StateCompleted && t.CompletedAt.IsZero() {
		t.CompletedAt = time.Now()
	}
	return nil
}

// UpdateProgress updates progress metrics on a tracked transfer.
func (q *Queue) UpdateProgress(p TransferProgress) {
	q.mu.Lock()
	defer q.mu.Unlock()
	t, ok := q.transfers[p.TransferID]
	if !ok {
		return
	}
	// Progress already in flight must not revive a transfer that has been stopped.
	if t.State == StatePaused || t.State == StateCancelled || t.State == StateFailed {
		return
	}
	t.TransferredBytes = p.BytesTransferred
	t.SpeedBps = p.SpeedBps
	t.ETASeconds = p.ETASeconds
	t.Percentage = p.Percentage
	// A per-file StateCompleted means one file was published, not that the transfer is done;
	// the transfer is completed explicitly once the whole offer has finished.
	if p.State != "" && p.State != StateCompleted {
		t.State = p.State
	}
}

// Pause marks an active transfer paused.
func (q *Queue) Pause(id string) error {
	return q.UpdateState(id, StatePaused, "")
}

// Resume marks a paused/interrupted transfer queued.
func (q *Queue) Resume(id string) error {
	return q.UpdateState(id, StateQueued, "")
}

// Cancel marks a transfer cancelled.
func (q *Queue) Cancel(id string) error {
	return q.UpdateState(id, StateCancelled, "")
}

// clone returns a copy that shares no mutable state with t. The queue stores and hands
// out copies only, so callers can serialise or inspect a transfer without holding the
// queue lock while progress updates keep arriving.
func clone(t *Transfer) *Transfer {
	c := *t
	c.Files = append([]TransferFile(nil), t.Files...)
	return &c
}

// Snapshot returns a copy of t that is safe to hand to another goroutine.
func Snapshot(t *Transfer) *Transfer {
	if t == nil {
		return nil
	}
	return clone(t)
}
