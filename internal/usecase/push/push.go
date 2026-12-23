// Package push keeps a person's phones and sends the queued alerts.
package push

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"time"

	"github.com/vickydk/weekset-api/internal/domain/push"
	"github.com/vickydk/weekset-api/internal/platform/logger"
	"github.com/vickydk/weekset-api/internal/port"
)

const (
	tokenMax    = 4096
	batch       = 50
	maxAttempts = 6
	// tooOld is when an alert would only confuse. The app has the notice.
	tooOld = time.Hour
	claim  = time.Minute
)

// Service saves phones and empties the queue.
type Service struct {
	Store  port.PushStore
	Sender port.PushSender
	Now    func() time.Time
}

// SaveDevice stores the phone the person signed in on.
func (s *Service) SaveDevice(ctx context.Context, userID, token, platform, language string) (string, error) {
	if token == "" || len(token) > tokenMax || !push.ValidPlatform(platform) || !push.ValidLanguage(language) {
		return "", push.ErrBadSettings
	}
	return s.Store.SaveDevice(ctx, port.Device{ID: newID(), UserID: userID, Token: token, Platform: platform, Language: language})
}

// RemoveDevice stops the alerts on one phone.
func (s *Service) RemoveDevice(ctx context.Context, userID, deviceID string) error {
	return s.Store.RemoveDevice(ctx, userID, deviceID)
}

// Settings is what the person wants to hear about.
func (s *Service) Settings(ctx context.Context, userID string) (push.Settings, error) {
	return s.Store.FindPushSettings(ctx, userID)
}

// SetSettings saves the person's choices.
func (s *Service) SetSettings(ctx context.Context, userID string, settings push.Settings) error {
	return s.Store.SavePushSettings(ctx, userID, settings)
}

// Deliver sends what is due and returns how many it took. One failed alert does
// not stop the others.
func (s *Service) Deliver(ctx context.Context) (int, error) {
	rows, err := s.Store.TakeDeliveries(ctx, batch, claim)
	if err != nil {
		return 0, err
	}
	for _, row := range rows {
		if err := s.deliver(ctx, row); err != nil {
			return len(rows), err
		}
	}
	return len(rows), nil
}

func (s *Service) deliver(ctx context.Context, row port.PushDelivery) error {
	body := push.Text(row.Kind, row.Device.Language, row.Settings)
	if body == "" || s.now().Sub(row.CreatedAt) > tooOld {
		return s.Store.FinishDelivery(ctx, row.ID)
	}
	err := s.Sender.Send(ctx, port.PushMessage{
		Token: row.Device.Token, Body: body, Kind: row.Kind, BookingID: row.BookingID, FitnessCenterID: row.FitnessCenterID,
	})
	switch {
	case err == nil:
		return s.Store.FinishDelivery(ctx, row.ID)
	case errors.Is(err, port.ErrPushRejected):
		if err := s.Store.DropToken(ctx, row.Device.Token); err != nil {
			return err
		}
		return s.Store.FinishDelivery(ctx, row.ID)
	}
	// The error can quote the token, so it stays off the log.
	logger.Get().Warn(ctx, "push failed", logger.Field{Key: "delivery", Val: row.ID}, logger.Field{Key: "attempt", Val: row.Attempts})
	if row.Attempts >= maxAttempts {
		return s.Store.FinishDelivery(ctx, row.ID)
	}
	return s.Store.RetryDelivery(ctx, row.ID, time.Duration(1<<row.Attempts)*10*time.Second)
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now().UTC()
}

func newID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}
