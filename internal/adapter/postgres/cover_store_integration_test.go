//go:build integration

package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vickydk/weekset-api/internal/domain/membership"
	"github.com/vickydk/weekset-api/internal/domain/schedule"
	"github.com/vickydk/weekset-api/internal/port"
	scheduleuc "github.com/vickydk/weekset-api/internal/usecase/schedule"
)

const (
	testOther   = "00000000-0000-4000-8000-0000000000d2"
	testManager = "00000000-0000-4000-8000-0000000000e1"
)

// branchStore is weekStore with memberships, a second trainer and a manager.
func branchStore(t *testing.T) (*Store, *scheduleuc.Service) {
	t.Helper()
	store := weekStore(t)
	ctx := context.Background()
	for _, statement := range []string{
		`INSERT INTO users (id, email, password_hash, display_name, account_type) VALUES
			('` + testOther + `', 'kim@harbor.club', 'hash', 'Kim', 'trainer'),
			('` + testManager + `', 'lee@harbor.club', 'hash', 'Lee', 'manager')`,
		`INSERT INTO memberships (id, user_id, fitness_center_id, role, status, branch_id)
		 SELECT id, id, '` + testCenter + `', account_type, 'active', CASE WHEN account_type <> 'manager' THEN '` + testBranch + `'::uuid END FROM users`,
		`INSERT INTO manager_branches (membership_id, fitness_center_id, branch_id) VALUES ('` + testManager + `', '` + testCenter + `', '` + testBranch + `')`,
	} {
		_, err := store.pool.Exec(ctx, statement)
		require.NoError(t, err)
	}
	require.NoError(t, store.AssignTrainer(ctx, port.Assignment{
		ID: newTestID(), FitnessCenterID: testCenter, BranchID: testBranch, ClientUserID: testClient, TrainerUserID: testTrainer,
		ClientMembershipID: testClient, TrainerMembershipID: testTrainer,
	}))
	return store, &scheduleuc.Service{Schedule: store, Users: store, Balance: store, Training: store, Centers: store}
}

func TestACoverMovesOneSession(t *testing.T) {
	store, svc := branchStore(t)
	ctx := context.Background()
	headers := membership.Headers{CenterID: testCenter}
	id, start := newTestID(), time.Now().UTC().Truncate(time.Hour).AddDate(0, 0, 3)
	require.NoError(t, store.InsertBooking(ctx, hour(id, start, "confirmed")))
	free, err := svc.FreeTrainers(ctx, testManager, id, headers)
	require.NoError(t, err)
	require.Len(t, free, 1)

	got, err := svc.Substitute(ctx, testManager, id, testOther, headers)
	require.NoError(t, err)
	assert.Equal(t, "Kim", got.TrainerName)
	assert.Equal(t, "Alex", got.CoverForName)
	busy := hour(newTestID(), start.Add(30*time.Minute), "requested")
	busy.TrainerUserID = testOther
	assert.ErrorIs(t, store.InsertBooking(ctx, busy), schedule.ErrHourBooked)
	require.NoError(t, store.InsertBooking(ctx, hour(newTestID(), start, "requested")), "Alex is free again")

	got, err = svc.AnswerCover(ctx, testClient, id, true, headers)
	require.NoError(t, err)
	require.NotNil(t, got.Consent)
	assert.True(t, *got.Consent)
	_, err = svc.Substitute(ctx, testManager, id, testTrainer, headers)
	assert.ErrorIs(t, err, schedule.ErrHourBooked)
	require.NoError(t, store.SaveOutcome(ctx, testCenter, id, testClient, schedule.StatusConfirmed, schedule.Outcome{Status: schedule.StatusCompleted}))
	rows, err := store.ListCompleted(ctx, testCenter, testClient, testTrainer, start.Add(time.Hour), 5)
	require.NoError(t, err)
	assert.Len(t, rows, 1, "the own trainer reads the history of a cover")
}

func TestOffboardIsOneTransaction(t *testing.T) {
	store, svc := branchStore(t)
	ctx := context.Background()
	headers := membership.Headers{CenterID: testCenter}
	start := time.Now().UTC().Truncate(time.Hour).AddDate(0, 0, 3)
	first, second := newTestID(), newTestID()
	require.NoError(t, store.InsertBooking(ctx, hour(first, start, "confirmed")))
	require.NoError(t, store.InsertBooking(ctx, hour(second, start.AddDate(0, 0, 1), "requested")))
	busy := hour(newTestID(), start, "confirmed")
	busy.TrainerUserID = testOther
	require.NoError(t, store.InsertBooking(ctx, busy))

	choices := []scheduleuc.ClientChoice{{ClientUserID: testClient, TrainerUserID: testManager}}
	_, err := svc.Offboard(ctx, testManager, testTrainer, choices, headers)
	require.Error(t, err)
	open, err := store.OpenOf(ctx, testCenter, testTrainer, time.Now())
	require.NoError(t, err)
	assert.Len(t, open, 2, "a refused choice changes nothing")

	choices[0].TrainerUserID = testOther
	done, err := svc.Offboard(ctx, testManager, testTrainer, choices, headers)
	require.NoError(t, err)
	assert.Equal(t, scheduleuc.Offboarded{Moved: 1, Cancelled: 1}, done)
	open, err = store.OpenOf(ctx, testCenter, testTrainer, time.Now())
	require.NoError(t, err)
	assert.Empty(t, open)
	trainer, _, err := store.AssignedTrainer(ctx, testCenter, testClient)
	require.NoError(t, err)
	assert.Equal(t, testOther, trainer)
	_, err = store.FindMember(ctx, testCenter, testTrainer)
	assert.Error(t, err)
	found, err := store.FindBooking(ctx, testCenter, first)
	require.NoError(t, err)
	assert.Equal(t, "cancelled", found.Status)
	assert.True(t, found.ByTrainer, "it was not the client who cancelled")
}
