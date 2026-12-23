//go:build integration

package postgres

import (
	"context"
	"crypto/rand"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vickydk/weekset-api/internal/domain/balance"
	"github.com/vickydk/weekset-api/internal/domain/schedule"
	"github.com/vickydk/weekset-api/internal/domain/training"
	"github.com/vickydk/weekset-api/internal/domain/user"
	"github.com/vickydk/weekset-api/internal/port"
)

func countNotices(t *testing.T, store *Store, userID, kind string) int {
	t.Helper()
	rows, err := store.ListNotifications(context.Background(), testCenter, userID)
	require.NoError(t, err)
	count := 0
	for _, row := range rows {
		if row.Kind == kind {
			assert.Equal(t, testClient, row.ClientUserID)
			count++
		}
	}
	return count
}

func entry(reason string, delta int) port.LedgerEntry {
	return port.LedgerEntry{
		ID: newTestID(), FitnessCenterID: testCenter, ClientUserID: testClient, TrainerUserID: testTrainer,
		ActorUserID: testTrainer, Reason: reason, Delta: delta, Note: "why",
	}
}

func TestLoggedSetsAndTheProfile(t *testing.T) {
	store := weekStore(t)
	ctx := context.Background()
	id := newTestID()
	require.NoError(t, store.InsertBooking(ctx, hour(id, time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC), "confirmed")))
	require.NoError(t, store.SaveLog(ctx, port.SessionLog{ID: newTestID(), BookingID: id, FitnessCenterID: testCenter, Sets: []port.SessionSet{
		{ExerciseName: "Squat", Reps: 5, Load: "9", Unit: "kg"}, {ExerciseName: "squat", Reps: 5, Load: "47.55", Unit: "kg"},
	}}, time.Time{}))
	_, err := store.pool.Exec(ctx, `UPDATE session_log_sets SET load = 'heavy', load_kg = NULL WHERE load = '9'`)
	require.NoError(t, err)
	sets, err := store.LoggedSets(ctx, testCenter, testClient)
	require.NoError(t, err)
	require.Len(t, sets, 1)
	assert.Equal(t, training.Load(4755), sets[0].Load)
	assert.Equal(t, "squat", sets[0].Key)

	profile := port.TrainingProfile{FitnessCenterID: testCenter, ClientUserID: testClient, Goal: "g", Limits: "left knee", CheckedOn: "2026-11-23", UpdatedBy: testClient}
	require.NoError(t, store.SaveProfile(ctx, profile))
	profile.Limits = "right knee"
	require.NoError(t, store.SaveProfile(ctx, profile))
	got, err := store.FindProfile(ctx, testCenter, testClient)
	require.NoError(t, err)
	assert.Equal(t, "right knee", got.Limits)
	assert.Equal(t, "2026-11-23", got.CheckedOn)
	require.NoError(t, store.DeleteProfile(ctx, testCenter, testClient))
	_, err = store.FindProfile(ctx, testCenter, testClient)
	assert.ErrorIs(t, err, user.ErrNotFound)
}

func TestSessionsThatEndTogetherGiveOneLowNotice(t *testing.T) {
	store := weekStore(t)
	ctx := context.Background()
	require.NoError(t, store.AddEntry(ctx, entry("opening", 5)))
	var wait sync.WaitGroup
	for i := range 4 {
		id := newTestID()
		require.NoError(t, store.InsertBooking(ctx, hour(id, time.Date(2026, 11, 2+i, 0, 0, 0, 0, time.UTC), "confirmed")))
		wait.Go(func() {
			assert.NoError(t, store.SaveOutcome(ctx, testCenter, id, testTrainer, schedule.StatusConfirmed, schedule.Outcome{Status: schedule.StatusNoShow, Counts: true}))
		})
	}
	wait.Wait()
	assert.Equal(t, 1, countNotices(t, store, testClient, balance.NoticeLow))
	assert.Equal(t, 1, countNotices(t, store, testTrainer, balance.NoticeLow))
	require.NoError(t, store.AddEntry(ctx, entry("correction", 4)))
	require.NoError(t, store.AddEntry(ctx, entry("correction", -4)))
	assert.Equal(t, 1, countNotices(t, store, testClient, balance.NoticeLow))
	require.NoError(t, store.AddEntry(ctx, entry("added", 4)))
	require.NoError(t, store.AddEntry(ctx, entry("correction", -4)))
	assert.Equal(t, 2, countNotices(t, store, testClient, balance.NoticeLow))
}

func TestTheValidUntilNoticeComesOnceInTheCentersDay(t *testing.T) {
	store := weekStore(t)
	ctx := context.Background()
	client, trainer := newTestID(), newTestID()
	_, err := store.pool.Exec(ctx, `
		INSERT INTO memberships (id, user_id, fitness_center_id, role, status, branch_id)
		VALUES ($1, $2, $5, 'client', 'active', $6), ($3, $4, $5, 'trainer', 'active', $6)`,
		client, testClient, trainer, testTrainer, testCenter, testBranch)
	require.NoError(t, err)
	require.NoError(t, store.AssignTrainer(ctx, port.Assignment{
		ID: newTestID(), FitnessCenterID: testCenter, BranchID: testBranch, ClientUserID: testClient, TrainerUserID: testTrainer,
		ClientMembershipID: client, TrainerMembershipID: trainer,
	}))
	require.NoError(t, store.AddEntry(ctx, entry("opening", 9)))
	require.NoError(t, store.SetValidUntil(ctx, testCenter, testClient, "2026-11-27"))
	// 17:00 UTC is midnight in Jakarta.
	for _, step := range []struct {
		now  time.Time
		want int
	}{
		{time.Date(2026, 11, 19, 16, 59, 0, 0, time.UTC), 0},
		{time.Date(2026, 11, 19, 17, 1, 0, 0, time.UTC), 1},
		{time.Date(2026, 11, 20, 17, 1, 0, 0, time.UTC), 1},
	} {
		require.NoError(t, store.NoticeValidUntil(ctx, step.now))
		assert.Equal(t, step.want, countNotices(t, store, testClient, balance.NoticeUntil), step.now)
		assert.Equal(t, step.want, countNotices(t, store, testTrainer, balance.NoticeUntil), step.now)
	}
}

func newTestID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}
