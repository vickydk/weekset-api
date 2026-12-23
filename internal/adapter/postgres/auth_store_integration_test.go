//go:build integration

package postgres

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vickydk/weekset-api/internal/domain/user"
	"github.com/vickydk/weekset-api/internal/port"
)

func TestAccountsAreUniqueByEmailAndByFirebase(t *testing.T) {
	ctx := context.Background()
	store := weekStore(t)
	old := user.User{ID: newTestID(), Email: "old@harbor.club", DisplayName: "Old", AccountType: user.AccountClient}
	ada := user.User{ID: newTestID(), Email: "ada@harbor.club", FirebaseID: "fb-ada", DisplayName: "Ada", AccountType: user.AccountTrainer}
	require.NoError(t, store.Create(ctx, old))
	require.NoError(t, store.Create(ctx, ada))

	found, err := store.FindByFirebaseID(ctx, "fb-ada")
	require.NoError(t, err)
	assert.Equal(t, ada, found)
	_, err = store.FindByFirebaseID(ctx, "")
	assert.ErrorIs(t, err, user.ErrNotFound, "an account without a sign-in is nobody's")

	again := ada
	again.ID, again.Email = newTestID(), "ada2@harbor.club"
	assert.ErrorIs(t, store.Create(ctx, again), user.ErrAlreadyRegistered)
	again.Email, again.FirebaseID = "ADA@harbor.club", "fb-ada2"
	assert.ErrorIs(t, store.Create(ctx, again), user.ErrEmailInUse)
	assert.ErrorIs(t, store.CreateCenter(ctx, port.CenterDraft{
		UserID: newTestID(), Email: "ada3@harbor.club", FirebaseID: "fb-ada", DisplayName: "Ada", CenterID: newTestID(),
		CenterName: "Ada", Timezone: "Asia/Jakarta", BranchID: newTestID(), BranchName: "Ada", MembershipID: newTestID(),
	}), user.ErrAlreadyRegistered)

	assert.ErrorIs(t, store.LinkFirebase(ctx, ada.ID, "fb-new"), user.ErrNotFound, "a sign-in is never replaced")
	assert.ErrorIs(t, store.LinkFirebase(ctx, old.ID, "fb-ada"), user.ErrNotFound)
	require.NoError(t, store.LinkFirebase(ctx, old.ID, "fb-old"))
	found, err = store.FindByFirebaseID(ctx, "fb-old")
	require.NoError(t, err)
	assert.Equal(t, old.ID, found.ID)
}
