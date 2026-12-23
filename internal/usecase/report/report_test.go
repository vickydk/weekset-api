package report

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

var inCenter = membership.Headers{CenterID: "center"}

func jakarta(day, hour, minute int) time.Time {
	return time.Date(2026, time.November, day, hour, minute, 0, 0, schedule.Zone("Asia/Jakarta"))
}

// twoBranches is a center with Alex and Maya downtown and Kim and Sam uptown.
func twoBranches(t *testing.T) (*Service, *memory.Store) {
	t.Helper()
	ctx := context.Background()
	store := memory.NewStore()
	require.NoError(t, store.CreateCenter(ctx, port.CenterDraft{CenterID: "center", BranchID: "downtown", BranchName: "Downtown", Timezone: "Asia/Jakarta"}))
	_, err := store.AddBranch(ctx, "center", "uptown", "Uptown")
	require.NoError(t, err)
	for id, row := range map[string][2]string{"alex": {"trainer", "downtown"}, "maya": {"client", "downtown"}, "kim": {"trainer", "uptown"}, "sam": {"client", "uptown"}} {
		require.NoError(t, store.Create(ctx, user.User{ID: id, Email: id + "@weekset.test", DisplayName: id, AccountType: user.AccountType(row[0])}))
		store.PutMemberships(id, []port.MembershipView{{Role: row[0], Status: "active", FitnessCenterID: "center", BranchID: row[1]}})
	}
	store.PutMemberships("lee", []port.MembershipView{{Role: "manager", Status: "active", FitnessCenterID: "center", Branches: []port.BranchView{{ID: "downtown"}}}})
	store.PutMemberships("owner", []port.MembershipView{{Role: "center_admin", Status: "active", FitnessCenterID: "center"}})
	return &Service{Schedule: store, Centers: store, Users: store, Now: func() time.Time { return jakarta(25, 9, 0).UTC() }}, store
}

func add(t *testing.T, store *memory.Store, trainer, client, branch, status string, start time.Time) {
	t.Helper()
	require.NoError(t, store.InsertBooking(context.Background(), port.Booking{
		ID: trainer + status + start.Format(time.RFC3339), FitnessCenterID: "center", BranchID: branch, TrainerUserID: trainer, ClientUserID: client,
		StartsAt: start.UTC(), EndsAt: start.Add(time.Hour).UTC(), Status: status,
	}))
}

func TestAWeekStartsOnMondayAtTheCenter(t *testing.T) {
	ctx := context.Background()
	svc, store := twoBranches(t)
	add(t, store, "alex", "maya", "downtown", "completed", jakarta(22, 23, 30))
	add(t, store, "alex", "maya", "downtown", "completed", jakarta(23, 0, 30))
	add(t, store, "alex", "maya", "downtown", "no_show", jakarta(29, 23, 30))
	add(t, store, "alex", "maya", "downtown", "late_cancelled", jakarta(30, 0, 0))
	add(t, store, "alex", "maya", "downtown", "confirmed", jakarta(26, 7, 0))
	week, err := svc.Weekly(ctx, "lee", "", inCenter)
	require.NoError(t, err)
	assert.Equal(t, "2026-11-23", week.Start)
	assert.Equal(t, Totals{Completed: 1, NoShow: 1}, week.Totals)
	assert.Equal(t, Totals{Completed: 1}, week.Previous)
	assert.Len(t, week.Sessions, 2, "the rows behind the totals")
	require.Len(t, week.Trainers, 1)
	assert.Equal(t, week.Totals, week.Trainers[0].Totals)

	next, err := svc.Weekly(ctx, "lee", "2026-11-30", inCenter)
	require.NoError(t, err)
	assert.Equal(t, Totals{LateCancelled: 1}, next.Totals)
	assert.Equal(t, week.Totals, next.Previous)
	_, err = svc.Weekly(ctx, "lee", "2026-11-24", inCenter)
	assert.Error(t, err)
}

func TestWhoReadsWhichBranch(t *testing.T) {
	ctx := context.Background()
	svc, store := twoBranches(t)
	add(t, store, "alex", "maya", "downtown", "completed", jakarta(23, 7, 0))
	add(t, store, "kim", "sam", "uptown", "completed", jakarta(23, 7, 0))
	for _, row := range []struct {
		caller, branch string
		want           int
	}{{"lee", "", 1}, {"owner", "", 2}, {"owner", "uptown", 1}} {
		week, err := svc.Weekly(ctx, row.caller, "", membership.Headers{CenterID: "center", BranchID: row.branch})
		require.NoError(t, err)
		assert.Equal(t, row.want, week.Totals.Completed, row)
	}
	for _, row := range [][2]string{{"lee", "uptown"}, {"owner", "elsewhere"}, {"alex", ""}, {"maya", ""}} {
		_, err := svc.Weekly(ctx, row[0], "", membership.Headers{CenterID: "center", BranchID: row[1]})
		require.Error(t, err, row)
	}
	_, err := svc.Weekly(ctx, "alex", "", inCenter)
	assert.ErrorIs(t, err, user.ErrNotFound)
}

func TestAClientToContactHadNothingAndHasNothing(t *testing.T) {
	for name, row := range map[string]struct {
		status string
		start  time.Time
		quiet  bool
	}{
		"trained 14 days ago":       {"completed", jakarta(11, 7, 0), false},
		"trained 15 days ago":       {"completed", jakarta(10, 7, 0), true},
		"booked in 14 days":         {"confirmed", time.Date(2026, 12, 9, 20, 0, 0, 0, schedule.Zone("Asia/Jakarta")), false},
		"booked in 15 days":         {"confirmed", time.Date(2026, 12, 10, 7, 0, 0, 0, schedule.Zone("Asia/Jakarta")), true},
		"only a cancelled session":  {"cancelled", jakarta(24, 7, 0), true},
		"a no-show is not a reason": {"no_show", jakarta(24, 7, 0), false},
	} {
		t.Run(name, func(t *testing.T) {
			svc, store := twoBranches(t)
			add(t, store, "alex", "maya", "downtown", row.status, row.start)
			week, err := svc.Weekly(context.Background(), "lee", "", inCenter)
			require.NoError(t, err)
			assert.Equal(t, row.quiet, len(week.Quiet) == 1)
			if name == "trained 15 days ago" {
				assert.True(t, row.start.Equal(week.Quiet[0].LastSession))
			}
		})
	}
}
