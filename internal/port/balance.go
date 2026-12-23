package port

import (
	"context"
	"time"
)

// LedgerEntry is one change of a client's sessions. Left is the balance after it.
type LedgerEntry struct {
	ID              string
	FitnessCenterID string
	ClientUserID    string
	TrainerUserID   string
	ActorUserID     string
	ActorName       string
	BookingID       string
	SessionAt       time.Time
	Delta           int
	Reason          string
	Note            string
	// ClientNote is what the client wrote when they reported this row.
	ClientNote string
	CreatedAt  time.Time
	Left       int
}

// Balance is the sum of a client's ledger. Started is false until the trainer
// enters the first number. ValidUntil is a date or empty.
type Balance struct {
	Started    bool
	Left       int
	ValidUntil string
	Entries    []LedgerEntry
}

// BalanceStore keeps the ledger. The rows a session uses are written by
// ScheduleStore, in the transaction that ends the session.
type BalanceStore interface {
	// FindBalance returns the newest entries first.
	FindBalance(ctx context.Context, centerID, clientID string, limit int) (Balance, error)
	// AddEntry writes an opening, an added, or a correction row. A second
	// opening is balance.ErrStarted, and any other first row is balance.ErrNotStarted.
	AddEntry(ctx context.Context, entry LedgerEntry) error
	// NoteEntry keeps what the client wrote about one row.
	NoteEntry(ctx context.Context, centerID, entryID, note string) error
	FindEntry(ctx context.Context, centerID, entryID string) (LedgerEntry, error)
	// NoticeValidUntil tells each client and trainer once when the valid-until
	// date is a week away, counted in the center's days.
	NoticeValidUntil(ctx context.Context, now time.Time) error
	SetValidUntil(ctx context.Context, centerID, clientID, date string) error
}
