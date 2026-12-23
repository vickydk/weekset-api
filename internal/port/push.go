package port

import (
	"context"
	"errors"
	"time"

	"github.com/vickydk/weekset-api/internal/domain/push"
)

// ErrPushRejected is a token the push service does not know any more.
var ErrPushRejected = errors.New("push token rejected")

// Device is one phone that a person signed in on.
type Device struct {
	ID       string
	UserID   string
	Token    string
	Platform string
	Language string
}

// PushMessage is one alert. It names a session and never describes one.
type PushMessage struct {
	Token           string
	Body            string
	Kind            string
	BookingID       string
	FitnessCenterID string
}

// PushSender sends one alert. It returns ErrPushRejected for a dead token.
type PushSender interface {
	Send(ctx context.Context, message PushMessage) error
}

// PushDelivery is a queued alert for one phone.
type PushDelivery struct {
	ID              int64
	Device          Device
	Kind            string
	BookingID       string
	FitnessCenterID string
	Settings        push.Settings
	Attempts        int
	CreatedAt       time.Time
}

// PushStore keeps the phones, the choices and the queue.
type PushStore interface {
	// SaveDevice returns the id of the phone. A token that belonged to another
	// account moves to this one, and its waiting alerts are dropped.
	SaveDevice(ctx context.Context, device Device) (string, error)
	RemoveDevice(ctx context.Context, userID, deviceID string) error
	FindPushSettings(ctx context.Context, userID string) (push.Settings, error)
	SavePushSettings(ctx context.Context, userID string, settings push.Settings) error
	// TakeDeliveries claims due alerts. Each comes back after the wait unless it
	// is finished before, so a stopped process loses none.
	TakeDeliveries(ctx context.Context, limit int, wait time.Duration) ([]PushDelivery, error)
	RetryDelivery(ctx context.Context, id int64, wait time.Duration) error
	FinishDelivery(ctx context.Context, id int64) error
	// DropToken forgets a phone the push service rejected.
	DropToken(ctx context.Context, token string) error
}
