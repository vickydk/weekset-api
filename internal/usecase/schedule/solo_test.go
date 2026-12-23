package scheduleuc

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vickydk/weekset-api/internal/adapter/memory"
	"github.com/vickydk/weekset-api/internal/domain/membership"
	"github.com/vickydk/weekset-api/internal/domain/schedule"
	"github.com/vickydk/weekset-api/internal/domain/user"
	"github.com/vickydk/weekset-api/internal/port"
)

func TestSoloDayDoesNotBookAnHour(t *testing.T) {
	store := memory.NewStore()
	require.NoError(t, store.Create(context.Background(), user.User{ID: "pt", Email: "pt@weekset.test", DisplayName: "Alex", AccountType: user.AccountTrainer}))
	require.NoError(t, store.Create(context.Background(), user.User{ID: "maya", Email: "maya@weekset.test", DisplayName: "Maya", AccountType: user.AccountClient}))
	require.NoError(t, store.CreateCenter(context.Background(), port.CenterDraft{CenterID: "center", BranchID: "branch", Timezone: "UTC"}))
	store.PutMemberships("pt", []port.MembershipView{{Role: "trainer", Status: "active", FitnessCenterID: "center", BranchID: "branch"}})
	store.PutMemberships("maya", []port.MembershipView{{Role: "client", Status: "active", FitnessCenterID: "center", BranchID: "branch"}})
	require.NoError(t, store.AssignTrainer(context.Background(), port.Assignment{FitnessCenterID: "center", BranchID: "branch", ClientUserID: "maya", TrainerUserID: "pt"}))
	svc := &Service{Schedule: store, Users: store}
	at(svc, time.Date(2026, 11, 23, 9, 0, 0, 0, time.UTC))

	plan, err := svc.AssignSolo(context.Background(), "pt", "maya", "2026-11-24", []port.SoloItem{{
		Slug: "squat", Sets: 3, Reps: 8, RestSeconds: 60,
	}}, false, membership.Headers{CenterID: "center"})
	require.NoError(t, err)
	assert.Equal(t, "2026-11-24", plan.PlanDate)

	rows, err := store.ListBookings(context.Background(), "center", "maya", "pt", time.Time{}, time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC))
	require.NoError(t, err)
	assert.Empty(t, rows)
	got, err := svc.Solo(context.Background(), "maya", "", "2026-11-24", membership.Headers{CenterID: "center"})
	require.NoError(t, err)
	require.Len(t, got.Items, 1)
	assert.Equal(t, "squat", got.Items[0].Slug)
}

func five() []port.SoloItem {
	return []port.SoloItem{
		{Slug: "squat", Sets: 2, Reps: 8}, {Slug: "lunge", Sets: 3, Reps: 8}, {CustomName: " cable fly ", Sets: 2, Reps: 12},
		{Slug: "plank", Sets: 1, Reps: 1}, {Slug: "seated-row", Sets: 3, Reps: 10, RestSeconds: 90},
	}
}

func TestAPlanIsWholeAndOnlyForTheAssignedTrainer(t *testing.T) {
	ctx := context.Background()
	svc, _ := jakartaWeek(t)
	at(svc, jakarta(2026, time.November, 20, 5, 0))
	plan, err := svc.AssignSolo(ctx, "alex", "maya", "2026-11-20", five(), false, inCenter)
	require.NoError(t, err, "05:00 on the 20th in Jakarta is the 19th in UTC")
	assert.Equal(t, "cable fly", plan.Items[2].CustomName)
	again, err := svc.AssignSolo(ctx, "alex", "maya", "2026-11-20", five()[:4], false, inCenter)
	require.NoError(t, err)
	assert.Equal(t, plan.ID, again.ID)
	assert.Len(t, again.Items, 4)
	for _, day := range []string{"2026-12-04", "2026-12-05"} {
		_, err = svc.AssignSolo(ctx, "alex", "maya", day, five(), false, inCenter)
		require.NoError(t, err)
	}
	next, err := svc.UpcomingSolo(ctx, "maya", inCenter)
	require.NoError(t, err)
	assert.Len(t, next, 2, "fourteen days ahead")

	for _, bad := range [][]port.SoloItem{
		nil, {{Slug: "nope", Sets: 1, Reps: 1}}, {{Slug: "squat", CustomName: "x", Sets: 1, Reps: 1}}, {{Sets: 1, Reps: 1}}, {{Slug: "squat", Reps: 1}},
	} {
		_, err = svc.AssignSolo(ctx, "alex", "maya", "2026-11-21", bad, false, inCenter)
		assert.Error(t, err)
	}
	_, err = svc.AssignSolo(ctx, "alex", "maya", "2026-11-19", five(), false, inCenter)
	assert.Error(t, err, "yesterday")
	_, err = svc.AssignSolo(ctx, "kim", "maya", "2026-11-21", five(), false, inCenter)
	assert.ErrorIs(t, err, user.ErrNotFound)
	_, err = svc.Solo(ctx, "kim", "maya", "2026-11-20", inCenter)
	assert.ErrorIs(t, err, user.ErrNotFound, "another trainer cannot read the plan")
	assert.ErrorIs(t, svc.DeleteSolo(ctx, "kim", "maya", "2026-11-20", inCenter), user.ErrNotFound)
	require.NoError(t, svc.DeleteSolo(ctx, "alex", "maya", "2026-11-20", inCenter))
	_, err = svc.Solo(ctx, "maya", "", "2026-11-20", inCenter)
	assert.ErrorIs(t, err, user.ErrNotFound)
}

func TestTheClientsResultStaysTheirs(t *testing.T) {
	ctx := context.Background()
	svc, store := jakartaWeek(t)
	_, err := svc.AddBalance(ctx, "alex", "maya", "opening", 6, "", inCenter)
	require.NoError(t, err)
	plan, err := svc.AssignSolo(ctx, "alex", "maya", "2026-11-20", five(), false, inCenter)
	require.NoError(t, err)
	sets := []port.SoloSet{{ExerciseName: "squat", Reps: 8, Load: "42,5", Done: true}, {ExerciseName: "squat", Reps: 8, Load: "90"}, {ExerciseName: "lunge", Reps: 8, Done: true}}
	save := func(finished bool) error {
		_, err := svc.LogSolo(ctx, "maya", plan.ID, "ok", sets, finished, inCenter)
		return err
	}
	require.NoError(t, save(false))
	begun, err := svc.Solo(ctx, "alex", "maya", "2026-11-20", inCenter)
	require.NoError(t, err)
	assert.True(t, begun.Logged)
	assert.False(t, begun.Finished, "one ticked set does not end the day")
	assert.Equal(t, 0, notices(t, store, "alex", "solo_done"))
	require.NoError(t, save(true))
	require.NoError(t, save(true))
	assert.Equal(t, 1, notices(t, store, "alex", "solo_done"))

	seen, err := svc.SoloResult(ctx, "alex", plan.ID, inCenter)
	require.NoError(t, err)
	assert.Equal(t, "42.5", seen.Sets[0].Load)
	_, err = svc.LogSolo(ctx, "alex", plan.ID, "", sets, true, inCenter)
	assert.ErrorIs(t, err, user.ErrNotFound)
	for _, other := range []string{"kim", "sam"} {
		_, err = svc.SoloResult(ctx, other, plan.ID, inCenter)
		assert.ErrorIs(t, err, user.ErrNotFound, other)
	}

	left, err := svc.ClientBalance(ctx, "maya", "", inCenter)
	require.NoError(t, err)
	assert.Equal(t, 6, left.Left)
	progress, _, err := svc.Progress(ctx, "maya", "", inCenter)
	require.NoError(t, err)
	require.Len(t, progress, 1, "only done sets with a load")
	assert.True(t, progress[0].Last().Solo)
	assert.Equal(t, "42.5", progress[0].Best.String())
	booked(t, store, "next", jakarta(2026, time.November, 23, 7, 0))
	draft, err := svc.Draft(ctx, "alex", "next", inCenter)
	require.NoError(t, err)
	assert.Equal(t, "empty", draft.Source, "a solo day is not the last session")
	assert.Len(t, draft.Exercises, 1)

	_, err = svc.AssignSolo(ctx, "alex", "maya", "2026-11-20", five()[:1], false, inCenter)
	assert.ErrorIs(t, err, schedule.ErrSoloLogged)
	assert.ErrorIs(t, svc.DeleteSolo(ctx, "alex", "maya", "2026-11-20", inCenter), schedule.ErrSoloLogged)
	_, err = svc.AssignSolo(ctx, "alex", "maya", "2026-11-20", five()[:1], true, inCenter)
	require.NoError(t, err)
	seen, err = svc.SoloResult(ctx, "maya", plan.ID, inCenter)
	require.NoError(t, err)
	assert.Len(t, seen.Sets, 3)

	at(svc, jakarta(2026, time.November, 21, 23, 59))
	require.NoError(t, save(true))
	at(svc, jakarta(2026, time.November, 22, 0, 0))
	assert.ErrorIs(t, save(true), schedule.ErrSoloClosed)
}
