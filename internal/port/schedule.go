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

// HeldHour is a requested or confirmed booking.
type HeldHour struct {
	StartsAt time.Time
	EndsAt   time.Time
}

// ScheduleStore keeps hours and, later, the bookings that occupy them.
type ScheduleStore interface {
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
	// FindPolicy returns user.ErrNotFound until the trainer saves one.
	FindPolicy(ctx context.Context, centerID, trainerID string) (schedule.Policy, error)
	SavePolicy(ctx context.Context, centerID, trainerID string, policy schedule.Policy) error
	// ChangeSeriesStatus moves every date of a series that is in from, in one
	// transaction, and returns how many moved.
	ChangeSeriesStatus(ctx context.Context, centerID, seriesID string, from, to schedule.Status) (int, error)
	SaveSeries(ctx context.Context, series Series, bookings []Booking) error
	SeriesBookings(ctx context.Context, centerID, seriesID string) ([]Booking, error)
	// SetComing keeps the first time, and needs a confirmed booking. Otherwise
	// it returns schedule.ErrStatusChanged.
	SetComing(ctx context.Context, centerID, bookingID string, at time.Time) error
	// MoveBooking makes the booking requested again at the new time.
	MoveBooking(ctx context.Context, centerID, bookingID string, start, end time.Time) error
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
	// Logged is true when the client has a result for the day.
	Logged bool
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
