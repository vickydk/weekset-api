//go:build integration

package postgres

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vickydk/weekset-api/internal/domain/schedule"
	"github.com/vickydk/weekset-api/internal/domain/user"
	"github.com/vickydk/weekset-api/internal/port"
)

func TestOneLinkConnectsOneClient(t *testing.T) {
	store := weekStore(t)
	ctx := context.Background()
	now := time.Now().UTC()
	draft := port.CenterDraft{
		UserID: newTestID(), Email: "kim@harbor.club", PasswordHash: "hash", DisplayName: "Kim", CenterID: newTestID(), CenterName: "Kim gym",
		Timezone: "Asia/Jakarta", BranchID: newTestID(), BranchName: "Kim gym", MembershipID: newTestID(),
	}
	require.NoError(t, store.CreateWorkspace(ctx, draft))
	assert.ErrorIs(t, store.CreateWorkspace(ctx, draft), user.ErrEmailInUse)
	owns, err := store.OwnsWorkspace(ctx, draft.CenterID, draft.UserID)
	require.NoError(t, err)
	assert.True(t, owns)
	owns, err = store.OwnsWorkspace(ctx, testCenter, testTrainer)
	require.NoError(t, err)
	assert.False(t, owns)

	invite := port.ClientInvite{
		ID: newTestID(), FitnessCenterID: draft.CenterID, BranchID: draft.BranchID, TrainerUserID: draft.UserID,
		ClientName: "Maya", TokenHash: "hash", ExpiresAt: now.Add(time.Hour),
	}
	require.NoError(t, store.SaveClientInvite(ctx, invite))
	found, err := store.FindClientInvite(ctx, "hash", now)
	require.NoError(t, err)
	assert.Equal(t, "Kim", found.TrainerName)
	assert.Equal(t, "Kim gym", found.CenterName)
	_, err = store.FindClientInvite(ctx, "hash", now.Add(2*time.Hour))
	assert.ErrorIs(t, err, user.ErrNotFound)
	assert.ErrorIs(t, store.RevokeClientInvite(ctx, draft.CenterID, draft.UserID, "not-an-id"), user.ErrNotFound)

	var joined atomic.Int32
	var wait sync.WaitGroup
	for i := range 6 {
		person := newTestID()
		_, err := store.pool.Exec(ctx, `INSERT INTO users (id, email, password_hash, display_name, account_type)
			VALUES ($1, $2, 'hash', 'Client', 'client')`, person, person+"@harbor.club")
		require.NoError(t, err, i)
		wait.Go(func() {
			member := newTestID()
			err := store.AcceptClientInvite(ctx, invite.ID,
				port.MembershipDraft{ID: member, UserID: person, FitnessCenterID: draft.CenterID, BranchID: draft.BranchID},
				port.Assignment{ID: newTestID(), FitnessCenterID: draft.CenterID, BranchID: draft.BranchID, ClientUserID: person,
					TrainerUserID: draft.UserID, ClientMembershipID: member, TrainerMembershipID: draft.MembershipID}, now)
			if err == nil {
				joined.Add(1)
			} else {
				assert.ErrorIs(t, err, user.ErrNotFound)
			}
		})
	}
	wait.Wait()
	assert.EqualValues(t, 1, joined.Load())
	clients, err := store.AssignedClients(ctx, draft.CenterID, draft.UserID)
	require.NoError(t, err)
	assert.Len(t, clients, 1)
}

func TestAMovedBookingIsRequestedAgain(t *testing.T) {
	store := weekStore(t)
	ctx := context.Background()
	id := newTestID()
	start := time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC)
	require.NoError(t, store.InsertBooking(ctx, hour(id, start, "confirmed")))
	require.NoError(t, store.SetComing(ctx, testCenter, id, start.Add(-2*time.Hour)))
	require.NoError(t, store.SetComing(ctx, testCenter, id, start.Add(-time.Hour)))
	got, err := store.FindBooking(ctx, testCenter, id)
	require.NoError(t, err)
	assert.True(t, got.ComingAt.Equal(start.Add(-2*time.Hour)))
	require.NoError(t, store.MoveBooking(ctx, testCenter, id, start.AddDate(0, 0, 1), start.AddDate(0, 0, 1).Add(time.Hour)))
	got, err = store.FindBooking(ctx, testCenter, id)
	require.NoError(t, err)
	assert.Equal(t, "requested", got.Status)
	assert.True(t, got.ComingAt.IsZero())
}

func TestABookingKeepsWhoCancelledIt(t *testing.T) {
	store := weekStore(t)
	ctx := context.Background()
	start := time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC)
	for i, actor := range []string{testTrainer, testClient} {
		id := newTestID()
		require.NoError(t, store.InsertBooking(ctx, hour(id, start.AddDate(0, 0, i), "confirmed")))
		require.NoError(t, store.SaveOutcome(ctx, testCenter, id, actor, schedule.StatusConfirmed, schedule.Outcome{Status: schedule.StatusCancelled}))
		got, err := store.FindBooking(ctx, testCenter, id)
		require.NoError(t, err)
		assert.Equal(t, actor == testTrainer, got.ByTrainer)
	}
	rows, err := store.ListBookings(ctx, testCenter, testClient, "", start, start.AddDate(0, 0, 7))
	require.NoError(t, err)
	require.Len(t, rows, 2)
	assert.NotEqual(t, rows[0].ByTrainer, rows[1].ByTrainer)
}
