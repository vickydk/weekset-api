package port

import (
	"context"
	"time"

	"github.com/vickydk/weekset-api/internal/domain/schedule"
)

// AvailabilityRule is one weekly hour for a trainer.
type AvailabilityRule struct {
	ID              string
	FitnessCenterID string
	BranchID        string
	TrainerUserID   string
	Weekday         int
	LocalStart      string
	LocalEnd        string
}

// AvailabilityException closes one concrete hour.
type AvailabilityException struct {
	ID              string
	FitnessCenterID string
	BranchID        string
	TrainerUserID   string
	StartsAt        time.Time
	EndsAt          time.Time
}

// HeldHour is a requested or confirmed booking, or the new hour of a move that
// still waits.
type HeldHour struct {
	StartsAt time.Time
	EndsAt   time.Time
}

// ScheduleStore keeps hours and, later, the bookings that occupy them.
type ScheduleStore interface {
	// Atomic runs every store call made with the inner context in one
	// transaction. A returned error undoes all of them.
	Atomic(ctx context.Context, work func(ctx context.Context) error) error
	// HoldTrainer makes changes of one trainer's hours wait for each other until
	// the transaction ends.
	HoldTrainer(ctx context.Context, trainerID string) error
	ReplaceRules(ctx context.Context, centerID, branchID, trainerID string, rules []AvailabilityRule) error
	ListRules(ctx context.Context, centerID, trainerID string) ([]AvailabilityRule, error)
	AddException(ctx context.Context, exception AvailabilityException) error
	DeleteException(ctx context.Context, trainerID, exceptionID string) error
	ListExceptions(ctx context.Context, centerID, trainerID string, from, to time.Time) ([]AvailabilityException, error)
	ListHeld(ctx context.Context, centerID, trainerID string, from, to time.Time) ([]HeldHour, error)
	CenterZone(ctx context.Context, centerID string) (string, error)
	AssignedTrainer(ctx context.Context, centerID, clientUserID string) (trainerID, branchID string, err error)
	InsertBooking(ctx context.Context, booking Booking) error
	ListBookings(ctx context.Context, centerID, clientID, trainerID string, from, to time.Time) ([]Booking, error)
	FindBooking(ctx context.Context, centerID, bookingID string) (Booking, error)
	ListCompleted(ctx context.Context, centerID, clientID, trainerID string, before time.Time, limit int) ([]Booking, error)
	// ChangeStatus moves one booking when it is still in one of the from
	// statuses. Otherwise it returns schedule.ErrStatusChanged.
	ChangeStatus(ctx context.Context, centerID, bookingID string, from []schedule.Status, to schedule.Status) error
	// SaveOutcome ends a session that is still in from. When the outcome
	// counts and the client's balance was started, it uses one session in the
	// same transaction. Otherwise it returns schedule.ErrStatusChanged.
	SaveOutcome(ctx context.Context, centerID, bookingID, actorID string, from schedule.Status, outcome schedule.Outcome) error
	// Waive makes a missed session that counts stop counting, and gives the
	// session back when one was used.
	Waive(ctx context.Context, centerID, bookingID, actorID string) error
	// FindPolicy returns user.ErrNotFound until the trainer saves one. A new
	// booking keeps a copy, so a later change leaves it as it was.
	FindPolicy(ctx context.Context, centerID, trainerID string) (schedule.Policy, error)
	SavePolicy(ctx context.Context, centerID, trainerID string, policy schedule.Policy) error
	// ChangeSeriesStatus moves every date of a series that is in from, in one
	// transaction, and returns how many moved.
	ChangeSeriesStatus(ctx context.Context, centerID, seriesID string, from, to schedule.Status) (int, error)
	// SaveSeries saves the dates that are free and returns the ids of the ones
	// another hour already holds. With no free date it saves nothing and
	// returns schedule.ErrNoFreeDates.
	SaveSeries(ctx context.Context, series Series, bookings []Booking) (clashed []string, err error)
	SeriesBookings(ctx context.Context, centerID, seriesID string) ([]Booking, error)
	// SetComing keeps the first time, and needs a confirmed booking. Otherwise
	// it returns schedule.ErrStatusChanged.
	SetComing(ctx context.Context, centerID, bookingID string, at time.Time) error
	// MoveBooking changes the time of a session that still waits for its first
	// answer. A confirmed session returns schedule.ErrStatusChanged.
	MoveBooking(ctx context.Context, centerID, bookingID string, start, end time.Time) error
	// AskMove holds a new hour for a confirmed session until expires. The old
	// hour stays booked. A session has one move at a time, or it returns
	// schedule.ErrMoveWaiting.
	AskMove(ctx context.Context, centerID, bookingID string, start, end, expires time.Time) error
	// ConfirmMove puts the session at the new hour and clears ComingAt. It
	// returns schedule.ErrMoveClosed when no move waits any more.
	ConfirmMove(ctx context.Context, centerID, bookingID string) error
	// DropMove frees the new hour. The session stays where it was.
	DropMove(ctx context.Context, centerID, bookingID string) error
	// GiveTo hands an open session to a trainer who is free then, or returns
	// schedule.ErrHourBooked. coverFor is the client's own trainer when this is
	// one covered session, and empty otherwise. A new person clears ComingAt,
	// the consent and a waiting move.
	GiveTo(ctx context.Context, centerID, bookingID, trainerID, coverFor string) error
	// SetConsent stores whether the cover trainer may read the goal, the limits
	// and the last session.
	SetConsent(ctx context.Context, centerID, bookingID string, share bool) error
	// OpenOf is every open session after an instant that this trainer trains, or
	// that another trainer covers for them.
	OpenOf(ctx context.Context, centerID, trainerID string, after time.Time) ([]Booking, error)
	// ClearHours deletes a leaving trainer's weekly hours, closed hours and open
	// invite links.
	ClearHours(ctx context.Context, centerID, trainerID string) error
	GiveSeries(ctx context.Context, centerID, clientID, fromTrainerID, toTrainerID string) error
	AddAudit(ctx context.Context, centerID string, event AuditEvent) error
	SaveSeriesSkip(ctx context.Context, centerID, branchID, seriesID, occurrence string) error
	AddNotification(ctx context.Context, notice Notification) error
	ListNotifications(ctx context.Context, centerID, userID string) ([]Notification, error)
	ReadNotification(ctx context.Context, centerID, userID, noticeID string) (Notification, error)
	// SaveLog writes the log and completes the booking in one transaction. seen
	// is the updated_at the caller edited, and zero for a first log.
	SaveLog(ctx context.Context, log SessionLog, seen time.Time) error
	FindLog(ctx context.Context, centerID, bookingID string) (SessionLog, error)
	// SaveSolo replaces the whole plan of one date and returns its id. When the
	// client already has a result it needs replaceLogged, or it returns
	// schedule.ErrSoloLogged. The result itself never changes.
	SaveSolo(ctx context.Context, plan SoloPlan, replaceLogged bool) (string, error)
	FindSoloByID(ctx context.Context, centerID, planID string) (SoloPlan, error)
	// ListSolos is every plan from one date to another, both included.
	ListSolos(ctx context.Context, centerID, clientID, from, to string) ([]SoloPlan, error)
	// DeleteSolo returns schedule.ErrSoloLogged when the client has a result.
	DeleteSolo(ctx context.Context, centerID, planID string) error
	// SaveSoloLog replaces the client's result. It sends notice the first time
	// the day is finished. A finished day stays finished.
	SaveSoloLog(ctx context.Context, log SoloLog, notice Notification) error
	FindSoloLog(ctx context.Context, centerID, planID string) (SoloLog, error)
	FindSolo(ctx context.Context, centerID, clientID, planDate string) (SoloPlan, error)
	AssignedClients(ctx context.Context, centerID, trainerID string) ([]AssignedClient, error)
	ListAudits(ctx context.Context, centerID string) ([]AuditEvent, error)
}

// Booking is one hour a client asked for.
type Booking struct {
	ID              string
	FitnessCenterID string
	BranchID        string
	TrainerUserID   string
	ClientUserID    string
	TrainerName     string
	ClientName      string
	SeriesID        string
	StartsAt        time.Time
	EndsAt          time.Time
	Status          string
	HasLog          bool
	// Counts is nil while the session is open.
	Counts *bool
	// ByTrainer is true for a session the trainer cancelled.
	ByTrainer bool
	// ComingAt is zero until the client says they will be there.
	ComingAt time.Time
	// Rule is the trainer's policy at the moment of booking. The store sets it.
	Rule schedule.Policy
	// CoverFor is the client's own trainer when another trainer takes this one
	// session, and empty otherwise.
	CoverFor     string
	CoverForName string
	// Consent is nil until the client answers whether the cover trainer may read
	// the goal, the limits and the last session.
	Consent *bool
	// Move is nil unless the client waits for an answer about a new hour.
	Move *PendingMove
}

// PendingMove is the new hour of a confirmed session, held until ExpiresAt.
type PendingMove struct {
	StartsAt  time.Time
	EndsAt    time.Time
	ExpiresAt time.Time
	AskedAt   time.Time
}

// AskedInTime reports whether a move waits that the client asked for before the
// cut-off. Until the trainer answers it, a cancel by the client is free.
func (b Booking) AskedInTime() bool {
	return b.Move != nil && !b.Move.AskedAt.After(b.Rule.Cutoff(b.StartsAt))
}

// Series is a fixed weekly pattern.
type Series struct {
	ID              string
	FitnessCenterID string
	BranchID        string
	TrainerUserID   string
	ClientUserID    string
	Weekday         int
	LocalStart      string
	LocalEnd        string
	StartsOn        string
}

// Notification is an in-app schedule update. Kind is the event. BookingID is the session.
type Notification struct {
	ID              string
	FitnessCenterID string
	UserID          string
	Kind            string
	BookingID       string
	ClientUserID    string
	Read            bool
	CreatedAt       time.Time
}

// SessionSet is one measured set. Load is kilograms.
type SessionSet struct {
	ExerciseName string
	Reps         int
	Load         string
	Unit         string
}

// SessionLog is the trainer's note for one booking.
type SessionLog struct {
	ID              string
	BookingID       string
	FitnessCenterID string
	BranchID        string
	Note            string
	UpdatedAt       time.Time
	Sets            []SessionSet
}

// SoloItem is one movement on a day the client does alone. It has a library
// slug or a typed name.
type SoloItem struct {
	Slug        string
	CustomName  string
	Sets        int
	Reps        int
	RestSeconds int
}

// SoloPlan is not a booking and does not hold an hour.
type SoloPlan struct {
	ID              string
	FitnessCenterID string
	BranchID        string
	ClientUserID    string
	TrainerUserID   string
	PlanDate        string
	Items           []SoloItem
	// Logged is true when the client has a result for the day, also after the
	// first ticked set.
	Logged bool
	// Finished is true when the client ended the day.
	Finished bool
}

// SoloSet is one planned set and whether it was done. Load is empty when the
// client did not enter one.
type SoloSet struct {
	ExerciseName string
	Reps         int
	Load         string
	Done         bool
}

// SoloLog is what the client did on a solo day.
type SoloLog struct {
	ID              string
	PlanID          string
	FitnessCenterID string
	Note            string
	Finished        bool
	UpdatedAt       time.Time
	Sets            []SoloSet
}

// AssignedClient is a person this trainer trains.
type AssignedClient struct {
	UserID      string
	DisplayName string
}

// AuditEvent stores ids only. It has no note, set, or load.
type AuditEvent struct {
	ActorID    string
	Action     string
	EntityType string
	EntityID   string
}
