package identity_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/fidraq/fidraq/khazina/internal/clients/email"
	"github.com/fidraq/fidraq/khazina/internal/identity"
	"github.com/fidraq/fidraq/khazina/internal/identity/store"
	"github.com/fidraq/fidraq/khazina/internal/testutil"
	"github.com/fidraq/fidraq/khazina/internal/testutil/seed"
)

type noMail struct{}

func (noMail) Send(context.Context, string, email.Template) error { return nil }

func TestAnOrganizationAndAnAPIKeyAreStampedWhenTheyHeldTheirLock(t *testing.T) {
	db := testutil.SetupIsolatedDB(t)
	account, user := seed.New(t, db.Pool).AccountWithOwner()
	slow := identity.New(testutil.HoldingPool(t, db.Pool), noMail{}, email.NewTemplates())
	background := context.Background()

	ctx, held := testutil.HoldAfterBegin(t, background, db.Pool)
	made := make(chan error, 1)
	var organizationID uuid.UUID
	go func() {
		var err error
		organizationID, err = slow.Organizations.Create(ctx, identity.CreateOrganizationRequest{UserID: user.ID, Name: "Najd Trading", AccountName: "Riyadh", IdempotencyKey: uuid.New()})
		made <- err
	}()
	waited := held.Begun()
	held.Release()
	require.NoError(t, <-made)
	var organization, member, first time.Time
	require.NoError(t, db.Pool.QueryRow(background, `
		SELECT o.created_at, m.created_at, a.created_at
		FROM organizations o
		JOIN organization_members m ON m.organization_id = o.id
		JOIN accounts a ON a.organization_id = o.id
		WHERE o.id = $1`, organizationID).Scan(&organization, &member, &first))
	require.True(t, organization.After(waited), "the organization is stamped after the wait, not when its transaction began")
	require.True(t, member.Equal(organization), "its owner joins at the time it is made")
	require.True(t, first.Equal(organization), "its first account is made at the same time")

	ctx, held = testutil.HoldAfterBegin(t, background, db.Pool)
	type result struct {
		key identity.APIKey
		err error
	}
	keyed := make(chan result, 1)
	go func() {
		key, _, err := slow.APIKeys.Create(ctx, identity.CreateAPIKeyRequest{UserID: user.ID, AccountID: account.ID, Environment: store.EnvironmentTest, Name: "Server"})
		keyed <- result{key, err}
	}()
	waited = held.Begun()
	held.Release()
	got := <-keyed
	require.NoError(t, got.err)
	require.True(t, got.key.CreatedAt.After(waited), "the key is stamped after the wait, not when its transaction began")
}
