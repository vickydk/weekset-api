package people

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vickydk/weekset-api/internal/adapter/memory"
	"github.com/vickydk/weekset-api/internal/domain/membership"
	"github.com/vickydk/weekset-api/internal/domain/user"
	"github.com/vickydk/weekset-api/internal/port"
)

// soloTrainers is Alex and Kim, each with their own workspace, and two clients.
func soloTrainers(t *testing.T) (*Service, *memory.Store, *time.Time) {
	t.Helper()
	ctx := context.Background()
	store := memory.NewStore()
	for _, name := range []string{"alex", "kim"} {
		require.NoError(t, store.CreateWorkspace(ctx, port.CenterDraft{
			UserID: name, Email: name + "@weekset.test", DisplayName: name, CenterID: name + "-gym", CenterName: name + " gym",
			Timezone: "Asia/Jakarta", BranchID: name + "-floor", BranchName: name + " gym", MembershipID: name + "-member",
		}))
	}
	for _, name := range []string{"maya", "sam"} {
		require.NoError(t, store.Create(ctx, user.User{ID: name, Email: name + "@weekset.test", DisplayName: name, AccountType: user.AccountClient}))
	}
	clock := time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)
	return &Service{Centers: store, Users: store, Workspaces: store, Now: func() time.Time { return clock }}, store, &clock
}

func TestALinkConnectsOneClientToTheTrainer(t *testing.T) {
	ctx := context.Background()
	svc, store, _ := soloTrainers(t)
	invite, token, err := svc.InviteClient(ctx, "alex", " Maya ", membership.Headers{})
	require.NoError(t, err)
	assert.Equal(t, "Maya", invite.ClientName)
	assert.NotContains(t, invite.TokenHash, token)

	seen, err := svc.PreviewClientInvite(ctx, token)
	require.NoError(t, err)
	assert.Equal(t, "alex", seen.TrainerName)
	assert.Equal(t, "alex gym", seen.CenterName)

	assert.ErrorIs(t, svc.AcceptClientInvite(ctx, "kim", token), ErrClientAccountOnly)
	require.NoError(t, svc.AcceptClientInvite(ctx, "maya", token))
	trainerID, _, err := store.AssignedTrainer(ctx, "alex-gym", "maya")
	require.NoError(t, err)
	assert.Equal(t, "alex", trainerID)

	assert.ErrorIs(t, svc.AcceptClientInvite(ctx, "sam", token), ErrInviteInvalid, "a link works once")
	open, err := svc.ClientInvites(ctx, "alex", membership.Headers{})
	require.NoError(t, err)
	assert.Empty(t, open)

	_, again, err := svc.InviteClient(ctx, "alex", "Maya", membership.Headers{})
	require.NoError(t, err)
	assert.ErrorIs(t, svc.AcceptClientInvite(ctx, "maya", again), membership.ErrAlreadyInCenter)
	require.NoError(t, svc.AcceptClientInvite(ctx, "sam", again), "a refused person does not use the link")
}

func TestARevokedExpiredOrUnknownLinkJoinsNobody(t *testing.T) {
	ctx := context.Background()
	svc, _, clock := soloTrainers(t)
	first, revoked, err := svc.InviteClient(ctx, "alex", "Maya", membership.Headers{})
	require.NoError(t, err)
	assert.ErrorIs(t, svc.RevokeClientInvite(ctx, "kim", first.ID, membership.Headers{}), user.ErrNotFound)
	require.NoError(t, svc.RevokeClientInvite(ctx, "alex", first.ID, membership.Headers{}))
	_, old, err := svc.InviteClient(ctx, "alex", "Maya", membership.Headers{})
	require.NoError(t, err)
	*clock = clock.Add(7 * 24 * time.Hour)
	for _, token := range []string{revoked, old, "", "guess"} {
		_, err := svc.PreviewClientInvite(ctx, token)
		assert.ErrorIs(t, err, ErrInviteInvalid)
		assert.ErrorIs(t, svc.AcceptClientInvite(ctx, "maya", token), ErrInviteInvalid)
	}
}

func TestATrainerInAClubCannotMakeALink(t *testing.T) {
	ctx := context.Background()
	svc, store, _ := soloTrainers(t)
	require.NoError(t, store.Create(ctx, user.User{ID: "lee", Email: "lee@weekset.test", AccountType: user.AccountTrainer}))
	store.PutMemberships("lee", []port.MembershipView{{Role: "trainer", Status: "active", FitnessCenterID: "club", BranchID: "floor"}})
	_, _, err := svc.InviteClient(ctx, "lee", "Maya", membership.Headers{})
	assert.ErrorIs(t, err, user.ErrNotFound)
	_, _, err = svc.InviteClient(ctx, "alex", "Maya", membership.Headers{CenterID: "kim-gym"})
	assert.Error(t, err)
}
