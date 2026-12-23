package port

import (
	"context"
	"time"

	"github.com/vickydk/weekset-api/internal/domain/training"
)

// TrainingProfile is a client's goal and physical limits. CheckedOn is a date.
type TrainingProfile struct {
	FitnessCenterID string
	ClientUserID    string
	Goal            string
	Limits          string
	CheckedOn       string
	UpdatedBy       string
	UpdatedAt       time.Time
}

// TrainingStore reads what a client did and what the trainer must know first.
type TrainingStore interface {
	// LoggedSets is every set of the client's completed sessions, and the
	// done sets with a load of their solo days, oldest first. A set whose old load is not a number is left out.
	LoggedSets(ctx context.Context, centerID, clientID string) ([]training.Set, error)
	// FindProfile returns user.ErrNotFound when the client has none.
	FindProfile(ctx context.Context, centerID, clientID string) (TrainingProfile, error)
	SaveProfile(ctx context.Context, profile TrainingProfile) error
	DeleteProfile(ctx context.Context, centerID, clientID string) error
}
