package scheduleuc

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vickydk/weekset-api/internal/adapter/memory"
	"github.com/vickydk/weekset-api/internal/domain/balance"
	"github.com/vickydk/weekset-api/internal/domain/membership"
	"github.com/vickydk/weekset-api/internal/domain/user"
	"github.com/vickydk/weekset-api/internal/port"
)

func booked(t *testing.T, store *memory.Store, id string, start time.Time) {
	t.Helper()
	require.NoError(t, store.InsertBooking(context.Background(), port.Booking{
		ID: id, FitnessCenterID: "center", BranchID: "branch", TrainerUserID: "alex", ClientUserID: "maya",
		StartsAt: start.UTC(), EndsAt: start.Add(time.Hour).UTC(), Status: "confirmed",
	}))
}

func kg(name string, reps int, load string) port.SessionSet {
	return port.SessionSet{ExerciseName: name, Reps: reps, Load: load, Unit: "kg"}
}

func TestADraftCopiesTheLastSessionWithoutItsNote(t *testing.T) {
	ctx := context.Background()
	svc, store := jakartaWeek(t)
	booked(t, store, "one", jakarta(2026, time.November, 9, 7, 0))
	booked(t, store, "two", jakarta(2026, time.November, 16, 7, 0))

	empty, err := svc.Draft(ctx, "alex", "one", inCenter)
	require.NoError(t, err)
	assert.Equal(t, "empty", empty.Source)

	_, err = svc.WriteLog(ctx, "alex", "one", "sore knee", []port.SessionSet{kg("Squat", 5, "47,5"), kg("row", 10, "30")}, time.Time{}, inCenter)
	require.NoError(t, err)
	draft, err := svc.Draft(ctx, "alex", "two", inCenter)
	require.NoError(t, err)
	assert.Equal(t, "last_session", draft.Source)
	assert.Empty(t, draft.Log.Note)
	assert.Equal(t, []port.SessionSet{kg("Squat", 5, "47.5"), kg("row", 10, "30")}, draft.Log.Sets)
	require.Len(t, draft.Exercises, 2)

	saved, err := svc.Draft(ctx, "alex", "one", inCenter)
	require.NoError(t, err)
	assert.Equal(t, "existing", saved.Source)
	assert.Equal(t, "sore knee", saved.Log.Note)
	assert.Empty(t, saved.Exercises, "a later or the same session is not an earlier load")

	for _, person := range []string{"maya", "kim", "lee"} {
		headers := inCenter
		if person == "lee" {
			headers = membership.Headers{BranchID: "branch"}
		}
		_, err := svc.Draft(ctx, person, "two", headers)
		assert.ErrorIs(t, err, user.ErrNotFound, person)
	}
}

func TestAWrongSetIsNamed(t *testing.T) {
	svc, store := jakartaWeek(t)
	booked(t, store, "one", jakarta(2026, time.November, 9, 7, 0))
	for want, sets := range map[string][]port.SessionSet{
		"check the load of squat, set 2": {kg("squat", 5, "40"), kg("squat", 5, "heavy")},
		"check the reps of row, set 1":   {kg("squat", 5, "40"), kg("row", 0, "40")},
		"check the exercise names":       {kg("  ", 5, "40")},
	} {
		_, err := svc.WriteLog(context.Background(), "alex", "one", "", sets, time.Time{}, inCenter)
		var access *membership.AccessError
		require.ErrorAs(t, err, &access)
		assert.Equal(t, want, access.Message)
	}
}

func TestClientsShowTheNextOpenSession(t *testing.T) {
	ctx := context.Background()
	svc, store := jakartaWeek(t)
	finished(t, store, "old", "maya", "alex", jakarta(2026, time.November, 9, 7, 0))
	booked(t, store, "later", jakarta(2026, time.November, 30, 7, 0))
	booked(t, store, "next", jakarta(2026, time.November, 23, 7, 0))

	cards, err := svc.ClientCards(ctx, "alex", inCenter)
	require.NoError(t, err)
	require.Len(t, cards, 2)
	assert.Equal(t, "next", cards[0].Next.ID)
	assert.Nil(t, cards[1].Next)

	page, err := svc.ClientPage(ctx, "alex", "maya", inCenter)
	require.NoError(t, err)
	require.Len(t, page.Recent, 1)
	_, err = svc.ClientPage(ctx, "kim", "maya", inCenter)
	assert.ErrorIs(t, err, user.ErrNotFound)
	_, err = svc.ClientCards(ctx, "maya", inCenter)
	assert.ErrorIs(t, err, user.ErrNotFound)
}

func TestClientAndTrainerSeeTheSameProgress(t *testing.T) {
	ctx := context.Background()
	svc, store := jakartaWeek(t)
	booked(t, store, "one", jakarta(2026, time.November, 9, 6, 0))
	_, err := svc.WriteLog(ctx, "alex", "one", "", []port.SessionSet{kg("Squat", 5, "9"), kg(" squat", 5, "10")}, time.Time{}, inCenter)
	require.NoError(t, err)

	own, zone, err := svc.Progress(ctx, "maya", "", inCenter)
	require.NoError(t, err)
	theirs, _, err := svc.Progress(ctx, "alex", "maya", inCenter)
	require.NoError(t, err)
	assert.Equal(t, own, theirs)
	require.Len(t, own, 1)
	assert.Equal(t, "10", own[0].Best.String())
	assert.Equal(t, "2026-11-09", own[0].Last().StartsAt.In(zone).Format(time.DateOnly))

	_, _, err = svc.Progress(ctx, "kim", "maya", inCenter)
	assert.ErrorIs(t, err, user.ErrNotFound)
	_, _, err = svc.Progress(ctx, "maya", "sam", inCenter)
	assert.ErrorIs(t, err, user.ErrNotFound)
	_, _, err = svc.Progress(ctx, "lee", "maya", membership.Headers{BranchID: "branch"})
	assert.ErrorIs(t, err, user.ErrNotFound)
}

func TestTheProfileIsForTheClientAndTheirTrainer(t *testing.T) {
	ctx := context.Background()
	svc, _ := jakartaWeek(t)
	at(svc, jakarta(2026, time.November, 20, 6, 0))
	saved, err := svc.SetProfile(ctx, "maya", "", " run 5 km ", "left knee", inCenter)
	require.NoError(t, err)
	assert.Equal(t, "2026-11-20", saved.CheckedOn, "the day is the center's, not UTC")

	seen, err := svc.Profile(ctx, "alex", "maya", inCenter)
	require.NoError(t, err)
	assert.Equal(t, "run 5 km", seen.Goal)
	assert.Equal(t, "left knee", seen.Limits)

	_, err = svc.Profile(ctx, "kim", "maya", inCenter)
	assert.ErrorIs(t, err, user.ErrNotFound)
	_, err = svc.SetProfile(ctx, "kim", "maya", "x", "", inCenter)
	assert.ErrorIs(t, err, user.ErrNotFound)
	_, err = svc.Profile(ctx, "lee", "maya", membership.Headers{BranchID: "branch"})
	assert.ErrorIs(t, err, user.ErrNotFound)
	_, err = svc.SetProfile(ctx, "maya", "", "", strings.Repeat("é", 501), inCenter)
	assert.Error(t, err)

	assert.ErrorIs(t, svc.DeleteProfile(ctx, "alex", inCenter), user.ErrNotFound)
	require.NoError(t, svc.DeleteProfile(ctx, "maya", inCenter))
	gone, err := svc.Profile(ctx, "alex", "maya", inCenter)
	require.NoError(t, err)
	assert.Empty(t, gone.Limits)
}

func notices(t *testing.T, store *memory.Store, userID, kind string) int {
	t.Helper()
	rows, err := store.ListNotifications(context.Background(), "center", userID)
	require.NoError(t, err)
	count := 0
	for _, row := range rows {
		if row.Kind == kind {
			count++
		}
	}
	return count
}

func TestOneLowNoticeForEachTopUp(t *testing.T) {
	ctx := context.Background()
	svc, store := jakartaWeek(t)
	step := func(reason string, delta, want int) {
		t.Helper()
		_, err := svc.AddBalance(ctx, "alex", "maya", reason, delta, "why", inCenter)
		require.NoError(t, err)
		assert.Equal(t, want, notices(t, store, "maya", balance.NoticeLow))
		assert.Equal(t, want, notices(t, store, "alex", balance.NoticeLow))
	}
	step("opening", 3, 0)
	step("correction", -1, 1)
	step("correction", -1, 1)
	step("correction", 3, 1)
	step("correction", -2, 1)
	step("added", 5, 1)
	step("correction", -5, 2)
}

func TestTheValidUntilNoticeUsesTheCentersDay(t *testing.T) {
	ctx := context.Background()
	svc, store := jakartaWeek(t)
	require.NoError(t, svc.SetValidUntil(ctx, "alex", "maya", "2026-11-27", inCenter))
	run := func(now time.Time, want int) {
		t.Helper()
		require.NoError(t, store.NoticeValidUntil(ctx, now.UTC()))
		assert.Equal(t, want, notices(t, store, "maya", balance.NoticeUntil))
	}
	run(jakarta(2026, time.November, 21, 9, 0), 0)
	_, err := svc.AddBalance(ctx, "alex", "maya", "opening", 9, "", inCenter)
	require.NoError(t, err)
	run(jakarta(2026, time.November, 19, 23, 59), 0)
	run(jakarta(2026, time.November, 20, 0, 1), 1)
	run(jakarta(2026, time.November, 21, 9, 0), 1)
	require.NoError(t, svc.SetValidUntil(ctx, "alex", "maya", "2026-11-28", inCenter))
	run(jakarta(2026, time.November, 21, 9, 0), 2)
}
