package scheduleuc

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vickydk/weekset-api/internal/domain/balance"
	"github.com/vickydk/weekset-api/internal/domain/membership"
	"github.com/vickydk/weekset-api/internal/domain/schedule"
	"github.com/vickydk/weekset-api/internal/domain/user"
)

func TestALogUsesOneSessionHoweverOftenItIsSaved(t *testing.T) {
	ctx := context.Background()
	svc, store := jakartaWeek(t)
	open(t, svc, 1)
	id := asked(t, store, schedule.StatusConfirmed)
	log, err := svc.WriteLog(ctx, "alex", id, "", oneSet, time.Time{}, inCenter)
	require.NoError(t, err)
	assert.Equal(t, 0, left(t, svc))
	_, err = svc.WriteLog(ctx, "alex", id, "", oneSet, time.Time{}, inCenter)
	assert.ErrorIs(t, err, schedule.ErrLogExists)
	_, err = svc.WriteLog(ctx, "alex", id, "better", oneSet, log.UpdatedAt, inCenter)
	require.NoError(t, err)
	assert.Equal(t, 0, left(t, svc))

	confirmed(t, "over", "maya", sessionStart.Add(24*time.Hour), store)
	_, err = svc.WriteLog(ctx, "alex", "over", "", oneSet, time.Time{}, inCenter)
	require.NoError(t, err)
	assert.Equal(t, -1, left(t, svc), "one session over does not block the log")
}

func TestSessionsBeforeTheFirstNumberAreNotCounted(t *testing.T) {
	ctx := context.Background()
	svc, store := jakartaWeek(t)
	id := asked(t, store, schedule.StatusConfirmed)
	at(svc, sessionStart)
	_, err := svc.NoShow(ctx, "alex", id, inCenter)
	require.NoError(t, err)
	found, err := svc.ClientBalance(ctx, "maya", "", inCenter)
	require.NoError(t, err)
	assert.False(t, found.Started)

	open(t, svc, 6)
	assert.Equal(t, 6, left(t, svc))
	_, err = svc.Waive(ctx, "alex", id, inCenter)
	require.NoError(t, err)
	assert.Equal(t, 6, left(t, svc), "a session that was never used is not given back")
}

func TestTheHistoryExplainsTheNumber(t *testing.T) {
	ctx := context.Background()
	svc, _ := jakartaWeek(t)
	_, err := svc.AddBalance(ctx, "alex", "maya", balance.ReasonAdded, 10, "", inCenter)
	assert.ErrorIs(t, err, balance.ErrNotStarted)
	open(t, svc, 2)
	_, err = svc.AddBalance(ctx, "alex", "maya", balance.ReasonOpening, 5, "", inCenter)
	assert.ErrorIs(t, err, balance.ErrStarted)
	_, err = svc.AddBalance(ctx, "alex", "maya", balance.ReasonAdded, 10, "", inCenter)
	require.NoError(t, err)
	found, err := svc.AddBalance(ctx, "alex", "maya", balance.ReasonCorrection, -1, "  one was free  ", inCenter)
	require.NoError(t, err)

	assert.Equal(t, 11, found.Left)
	require.Len(t, found.Entries, 3)
	assert.Equal(t, "one was free", found.Entries[0].Note)
	assert.Equal(t, "Alex", found.Entries[0].ActorName)
	assert.Equal(t, []int{11, 12, 2}, []int{found.Entries[0].Left, found.Entries[1].Left, found.Entries[2].Left})

	for name, entry := range map[string]struct {
		reason string
		delta  int
		note   string
	}{
		"added nothing": {balance.ReasonAdded, 0, ""}, "added a negative": {balance.ReasonAdded, -1, ""},
		"correction without a note": {balance.ReasonCorrection, 1, "  "}, "too many": {balance.ReasonAdded, 201, ""},
		"a reason a session writes": {"completed", -1, ""},
	} {
		_, err := svc.AddBalance(ctx, "alex", "maya", entry.reason, entry.delta, entry.note, inCenter)
		var denied *membership.AccessError
		assert.ErrorAs(t, err, &denied, name)
	}
}

func TestTheBalanceIsBetweenTheClientAndTheTrainer(t *testing.T) {
	ctx := context.Background()
	svc, store := jakartaWeek(t)
	open(t, svc, 6)
	require.NoError(t, svc.SetValidUntil(ctx, "alex", "maya", "2027-03-31", inCenter))
	found, err := svc.ClientBalance(ctx, "maya", "", inCenter)
	require.NoError(t, err)
	assert.Equal(t, "2027-03-31", found.ValidUntil)

	manager := membership.Headers{CenterID: "center", BranchID: "branch"}
	for _, call := range []struct{ caller, client string }{{"kim", "maya"}, {"lee", "maya"}, {"lee", ""}, {"sam", "maya"}, {"maya", "sam"}} {
		_, err := svc.ClientBalance(ctx, call.caller, call.client, manager)
		assert.ErrorIs(t, err, user.ErrNotFound, "%s reading %q", call.caller, call.client)
	}
	for _, caller := range []string{"maya", "kim", "lee"} {
		_, err := svc.AddBalance(ctx, caller, "maya", balance.ReasonAdded, 10, "", manager)
		assert.ErrorIs(t, err, user.ErrNotFound)
		assert.ErrorIs(t, svc.SetValidUntil(ctx, caller, "maya", "", manager), user.ErrNotFound)
	}

	assert.ErrorIs(t, svc.ReportEntry(ctx, "sam", found.Entries[0].ID, "", inCenter), user.ErrNotFound)
	require.Error(t, svc.ReportEntry(ctx, "maya", found.Entries[0].ID, strings.Repeat("x", 201), inCenter))
	require.NoError(t, svc.ReportEntry(ctx, "maya", found.Entries[0].ID, " I did not train ", inCenter))
	read, err := svc.ClientBalance(ctx, "alex", "maya", inCenter)
	require.NoError(t, err)
	assert.Equal(t, "I did not train", read.Entries[0].ClientNote)
	notices, err := store.ListNotifications(ctx, "center", "alex")
	require.NoError(t, err)
	require.Len(t, notices, 1)
	assert.Equal(t, "balance_report", notices[0].Kind)
	assert.Equal(t, "maya", notices[0].ClientUserID)
}
