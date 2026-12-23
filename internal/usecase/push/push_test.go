package push

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vickydk/weekset-api/internal/adapter/memory"
	"github.com/vickydk/weekset-api/internal/domain/push"
	"github.com/vickydk/weekset-api/internal/port"
)

type sender struct {
	sent []port.PushMessage
	fail map[string]error
}

func (s *sender) Send(_ context.Context, message port.PushMessage) error {
	s.sent = append(s.sent, message)
	return s.fail[message.Token]
}

func queued(id int64, token, kind string, created time.Time) port.PushDelivery {
	return port.PushDelivery{
		ID: id, Device: port.Device{Token: token, Language: "id"}, Kind: kind, BookingID: "booking", Settings: push.DefaultSettings, CreatedAt: created,
	}
}

func TestDeliverSendsWhatIsDue(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC)
	store, out := memory.NewStore(), &sender{fail: map[string]error{"dead": port.ErrPushRejected, "busy": errors.New("503")}}
	svc := &Service{Store: store, Sender: out, Now: func() time.Time { return now }}
	for _, token := range []string{"good", "dead", "busy"} {
		_, err := svc.SaveDevice(ctx, "maya", token, "ios", "id")
		require.NoError(t, err)
	}
	store.Queued(queued(1, "dead", "confirmed", now))
	store.Queued(queued(2, "busy", "confirmed", now))
	store.Queued(queued(3, "good", "confirmed", now))
	store.Queued(queued(4, "good", "balance_low", now))
	store.Queued(queued(5, "good", "confirmed", now.Add(-2*time.Hour)))

	taken, err := svc.Deliver(ctx)
	require.NoError(t, err)
	assert.Equal(t, 5, taken)
	assert.Len(t, out.sent, 3, "a private or an old notice is not sent")
	assert.Equal(t, "Sesi dikonfirmasi.", out.sent[2].Body)
	require.Len(t, store.Queue(), 1)
	assert.Equal(t, int64(2), store.Queue()[0].ID)
	assert.Len(t, store.Devices(), 2, "a rejected token is gone")
	for range maxAttempts - 1 {
		_, err = svc.Deliver(ctx)
		require.NoError(t, err)
	}
	assert.Empty(t, store.Queue(), "it gives up")
}

func TestAPhoneBelongsToOneAccount(t *testing.T) {
	ctx := context.Background()
	store := memory.NewStore()
	svc := &Service{Store: store}
	first, err := svc.SaveDevice(ctx, "maya", "phone", "ios", "en")
	require.NoError(t, err)
	again, err := svc.SaveDevice(ctx, "maya", "phone", "ios", "id")
	require.NoError(t, err)
	assert.Equal(t, first, again)
	second, err := svc.SaveDevice(ctx, "sam", "phone", "ios", "en")
	require.NoError(t, err)
	require.Len(t, store.Devices(), 1)
	assert.Error(t, svc.RemoveDevice(ctx, "maya", second))
	require.NoError(t, svc.RemoveDevice(ctx, "sam", second))
	assert.Empty(t, store.Devices())
	_, err = svc.SaveDevice(ctx, "maya", "phone", "web", "en")
	assert.ErrorIs(t, err, push.ErrBadSettings)
}
