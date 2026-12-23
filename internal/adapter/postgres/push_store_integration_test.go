//go:build integration

package postgres

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vickydk/weekset-api/internal/domain/push"
	"github.com/vickydk/weekset-api/internal/port"
)

func TestANoticeIsQueuedInItsOwnTransaction(t *testing.T) {
	store := weekStore(t)
	ctx := context.Background()
	id := newTestID()
	require.NoError(t, store.InsertBooking(ctx, hour(id, time.Now().UTC().AddDate(0, 0, 3), "confirmed")))
	device, err := store.SaveDevice(ctx, port.Device{ID: newTestID(), UserID: testClient, Token: "phone", Platform: "ios", Language: "id"})
	require.NoError(t, err)
	notice := port.Notification{ID: newTestID(), FitnessCenterID: testCenter, UserID: testClient, Kind: "confirmed", BookingID: id}

	undone := errors.New("undone")
	require.ErrorIs(t, store.Atomic(ctx, func(ctx context.Context) error {
		require.NoError(t, store.AddNotification(ctx, notice))
		return undone
	}), undone)
	rows, err := store.TakeDeliveries(ctx, 10, time.Minute)
	require.NoError(t, err)
	assert.Empty(t, rows)

	require.NoError(t, store.AddNotification(ctx, notice))
	require.NoError(t, store.SavePushSettings(ctx, testClient, push.Settings{Requests: true}))
	rows, err = store.TakeDeliveries(ctx, 10, time.Minute)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, id, rows[0].BookingID)
	assert.Equal(t, "id", rows[0].Device.Language)
	assert.False(t, rows[0].Settings.Changes)
	again, err := store.TakeDeliveries(ctx, 10, time.Minute)
	require.NoError(t, err)
	assert.Empty(t, again, "a claimed alert waits")
	require.NoError(t, store.RetryDelivery(ctx, rows[0].ID, 0))
	again, err = store.TakeDeliveries(ctx, 10, time.Minute)
	require.NoError(t, err)
	require.Len(t, again, 1)
	assert.Equal(t, 2, again[0].Attempts)

	moved, err := store.SaveDevice(ctx, port.Device{ID: newTestID(), UserID: testTrainer, Token: "phone", Platform: "ios", Language: "en"})
	require.NoError(t, err)
	assert.NotEqual(t, device, moved)
	require.NoError(t, store.RetryDelivery(ctx, rows[0].ID, 0))
	again, err = store.TakeDeliveries(ctx, 10, time.Minute)
	require.NoError(t, err)
	assert.Empty(t, again, "the new owner of the phone gets nothing of the old one")

	inbox, err := store.ListNotifications(ctx, testCenter, testClient)
	require.NoError(t, err)
	require.Len(t, inbox, 1)
	assert.Equal(t, "confirmed", inbox[0].Kind)
	assert.Equal(t, id, inbox[0].BookingID)
}

func TestADeletionRequestIsKeptOnce(t *testing.T) {
	store := weekStore(t)
	ctx := context.Background()
	for _, person := range []string{testClient, testTrainer, testClient} {
		require.NoError(t, store.RequestDeletion(ctx, person))
	}
	var rows int
	require.NoError(t, store.pool.QueryRow(ctx, `SELECT count(*) FROM account_deletion_requests`).Scan(&rows))
	assert.Equal(t, 2, rows)
}

func TestTheLibraryHasTwelveMovementsWithoutFiles(t *testing.T) {
	store := weekStore(t)
	rows, err := store.ListExercises(context.Background())
	require.NoError(t, err)
	require.Len(t, rows, 12)
	assert.Nil(t, rows[0].LoopURL)
	assert.Nil(t, rows[0].CueEN)
}
