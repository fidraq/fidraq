package server

import (
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	"github.com/fidraq/fidraq/khazina/internal/pkg/publicid"
	workspacepbv1 "github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/dashboard/workspace/v1"
)

func (b *browser) signIn(address string) {
	b.a.t.Helper()
	require.NoError(b.a.t, b.start(address))
	require.NoError(b.a.t, b.verify(b.a.lastCode()))
}

func (b *browser) createOrganization(name, requestID string) (*workspacepbv1.Organization, error) {
	return b.create(name+" org", name, requestID)
}

func (b *browser) create(organization, account, requestID string) (*workspacepbv1.Organization, error) {
	headers, _ := b.send()
	return b.a.work.CreateOrganization(with(b.a.ctx, headers), &workspacepbv1.CreateOrganizationRequest{DisplayName: organization, AccountDisplayName: account, IdempotencyKey: requestID})
}

func (b *browser) rename(id, name string) (*workspacepbv1.Organization, error) {
	headers, _ := b.send()
	return b.a.work.UpdateOrganization(with(b.a.ctx, headers), &workspacepbv1.UpdateOrganizationRequest{OrganizationId: id, Organization: &workspacepbv1.Organization{DisplayName: name}})
}

func (b *browser) setName(name string, paths ...string) (*workspacepbv1.User, error) {
	headers, _ := b.send()
	r := &workspacepbv1.UpdateUserRequest{User: &workspacepbv1.User{DisplayName: name}}
	if len(paths) > 0 {
		r.UpdateMask = &fieldmaskpb.FieldMask{Paths: paths}
	}
	return b.a.work.UpdateUser(with(b.a.ctx, headers), r)
}

func TestOnboardingNamesThePersonAndCreatesTheirFirstAccount(t *testing.T) {
	a := build(t, 100)
	b := a.browser()
	b.signIn("abualbaqa.alrundi@example.com")

	user, err := b.setName("  Saleh Al-Rundi  ")
	require.NoError(t, err)
	require.Equal(t, "Saleh Al-Rundi", user.GetDisplayName())
	require.Equal(t, "abualbaqa.alrundi@example.com", user.GetEmail())

	organization, err := b.create("Saleh's organization", "Gharnata Coffee", uuid.NewString())
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(organization.Id, "org_"))
	require.Equal(t, "Saleh's organization", organization.DisplayName)
	require.Equal(t, "Gharnata Coffee", organization.Accounts[0].DisplayName)
	require.Equal(t, workspacepbv1.Organization_OWNER, organization.Role)
	require.Len(t, organization.Accounts, 1)
	require.True(t, strings.HasPrefix(organization.Accounts[0].Id, "acct_"))

	ws, err := b.workspace()
	require.NoError(t, err)
	require.Equal(t, "Saleh Al-Rundi", ws.GetUser().GetDisplayName())
	require.Len(t, ws.Organizations, 1)
	require.Equal(t, organization.Accounts[0].Id, ws.Organizations[0].Accounts[0].Id)
}

func TestSendingTheSameRequestIDAgainCreatesNothingNew(t *testing.T) {
	a := build(t, 100)
	b := a.browser()
	b.signIn("abualbaqa.alrundi@example.com")
	requestID := uuid.NewString()

	var wg sync.WaitGroup
	ids := make([]string, 4)
	for i := range ids {
		wg.Go(func() {
			organization, err := b.createOrganization("Gharnata Coffee", requestID)
			require.NoError(t, err)
			ids[i] = organization.Id
		})
	}
	wg.Wait()
	for _, id := range ids {
		require.Equal(t, ids[0], id, "a double click or a retry gives back the same organization")
	}
	ws, err := b.workspace()
	require.NoError(t, err)
	require.Len(t, ws.Organizations, 1)

	require.Equal(t, "IDEMPOTENCY_KEY_REUSED", explain(t, second(b.createOrganization("Another Shop", requestID))).reason)
	require.Equal(t, "IDEMPOTENCY_KEY_REUSED", explain(t, second(b.create("Gharnata Coffee org", "Another Shop", requestID))).reason, "the account name counts too")

	_, err = b.rename(ids[0], "Renamed")
	require.NoError(t, err)
	again, err := b.createOrganization("Gharnata Coffee", requestID)
	require.NoError(t, err, "a retry still matches after a rename")
	require.Equal(t, ids[0], again.Id)
}

func TestOnePersonOwnsAtMostTenOrganizations(t *testing.T) {
	a := build(t, 100)
	b := a.browser()
	b.signIn("abualbaqa.alrundi@example.com")
	for range 10 {
		_, err := b.createOrganization("Shop", uuid.NewString())
		require.NoError(t, err)
	}

	require.Equal(t, "ORGANIZATIONS_EXHAUSTED", explain(t, second(b.createOrganization("Shop", uuid.NewString()))).reason)

	other := a.browser()
	other.signIn("omar@example.com")
	_, err := other.createOrganization("Shop", uuid.NewString())
	require.NoError(t, err, "the limit is per person")
}

func TestNamesMustBeOneLineOfAtMostAHundredCharacters(t *testing.T) {
	a := build(t, 100)
	b := a.browser()
	b.signIn("abualbaqa.alrundi@example.com")

	for name, want := range map[string]string{
		"   ":                    "FIELD_REQUIRED",
		strings.Repeat("ق", 101): "TEXT_TOO_LONG",
		"Gharnata\nCoffee":       "TEXT_NOT_ONE_LINE",
		"Gharnata\u202eCoffee":   "TEXT_NOT_ONE_LINE",
		"Gharnata\u2066Coffee":   "TEXT_NOT_ONE_LINE",
		"Gharnata\u2029Coffee":   "TEXT_NOT_ONE_LINE",
	} {
		require.Equal(t, want, explain(t, second(b.create(name, "Shop", uuid.NewString()))).reason, "organization %q", name)
		require.Equal(t, want, explain(t, second(b.create("Org", name, uuid.NewString()))).reason, "account %q", name)
		if strings.TrimSpace(name) != "" {
			require.Equal(t, want, explain(t, second(b.setName(name))).reason, "user %q", name)
		}
	}
	_, err := b.create(strings.Repeat("ق", 100), "  "+strings.Repeat("ق", 100)+"  ", uuid.NewString())
	require.NoError(t, err, "100 Arabic letters fit, and the spaces around them don't count")

	long := explain(t, second(b.create("Org", strings.Repeat("ق", 101), uuid.NewString())))
	require.Equal(t, "account_display_name", long.metadata["field"])
	require.Contains(t, long.message, "100")

	require.Equal(t, "FIELD_REQUIRED", explain(t, second(b.setName("", "display_name"))).reason, "a name can't be cleared")
	require.Equal(t, "UPDATE_MASK_INVALID", explain(t, second(b.setName("Saleh", "email"))).reason, "the email can't change here")
}

func TestOnboardingNeedsASession(t *testing.T) {
	a := build(t, 100)
	b := a.browser()

	require.Equal(t, "SIGN_IN_AGAIN", explain(t, second(b.createOrganization("Shop", uuid.NewString()))).reason)
	require.Equal(t, "SIGN_IN_AGAIN", explain(t, second(b.setName("Saleh"))).reason)
}

func second[T any](_ T, err error) error {
	return err
}

func TestOwnersAndAdminsRenameTheirOrganizationAndNoOneElseCan(t *testing.T) {
	a := build(t, 100)
	owner := a.browser()
	owner.signIn("abualbaqa.alrundi@example.com")
	organization, err := owner.createOrganization("Gharnata", uuid.NewString())
	require.NoError(t, err)

	renamed, err := owner.rename(organization.Id, "  Gharnata Group  ")
	require.NoError(t, err)
	require.Equal(t, "Gharnata Group", renamed.DisplayName)
	ws, err := owner.workspace()
	require.NoError(t, err)
	require.Equal(t, "Gharnata Group", ws.Organizations[0].DisplayName)

	stranger := a.browser()
	stranger.signIn("omar@example.com")
	require.Equal(t, "NOT_FOUND", explain(t, second(stranger.rename(organization.Id, "Mine now"))).reason, "an organization you're not in doesn't exist for you")

	id := a.decodeOrg(organization.Id)
	for role, want := range map[string]string{"member": "PERMISSION_DENIED", "admin": ""} {
		teammate := a.browser()
		teammate.signIn(role + "@example.com")
		a.join(role+"@example.com", id, role)
		_, err := teammate.rename(organization.Id, "By "+role)
		if want == "" {
			require.NoError(t, err)
		} else {
			require.Equal(t, want, explain(t, err).reason)
		}
	}

	blank := explain(t, second(owner.rename(organization.Id, "   ")))
	require.Equal(t, "FIELD_REQUIRED", blank.reason)
	require.Equal(t, "organization.display_name", blank.metadata["field"], "the field path starts from the request")
	require.Equal(t, "FIELD_PATTERN", explain(t, second(owner.rename("org_nope", "Gharnata"))).reason)
}

func (a *api) decodeOrg(id string) uuid.UUID {
	a.t.Helper()
	decoded, err := publicid.Decode(publicid.Org, id)
	require.NoError(a.t, err)
	return decoded
}

func (a *api) join(address string, organization uuid.UUID, role string) {
	a.t.Helper()
	tag, err := a.db.Exec(a.ctx, "INSERT INTO organization_members (organization_id, user_id, role) SELECT $1, id, $3 FROM users WHERE email = $2", organization, address, role)
	require.NoError(a.t, err)
	require.EqualValues(a.t, 1, tag.RowsAffected(), "%s must sign in before joining", address)
}

func (b *browser) renameAccount(id, name string) (*workspacepbv1.Account, error) {
	headers, _ := b.send()
	return b.a.work.UpdateAccount(with(b.a.ctx, headers), &workspacepbv1.UpdateAccountRequest{AccountId: id, Account: &workspacepbv1.Account{DisplayName: name}})
}

func TestOwnersAndAdminsRenameTheirBusinessAndNoOneElseCan(t *testing.T) {
	a := build(t, 100)
	owner := a.browser()
	owner.signIn("abualbaqa.alrundi@example.com")
	organization, err := owner.createOrganization("Gharnata", uuid.NewString())
	require.NoError(t, err)
	account := organization.Accounts[0]

	renamed, err := owner.renameAccount(account.Id, "  Gharnata Coffee  ")
	require.NoError(t, err)
	require.Equal(t, account.Id, renamed.Id)
	require.Equal(t, "Gharnata Coffee", renamed.DisplayName)
	ws, err := owner.workspace()
	require.NoError(t, err)
	require.Equal(t, "Gharnata Coffee", ws.Organizations[0].Accounts[0].DisplayName)
	require.Equal(t, "Gharnata org", ws.Organizations[0].DisplayName, "renaming the business leaves the organization alone")

	stranger := a.browser()
	stranger.signIn("omar@example.com")
	require.Equal(t, "NOT_FOUND", explain(t, second(stranger.renameAccount(account.Id, "Mine now"))).reason, "an account outside your organizations doesn't exist for you")

	id := a.decodeOrg(organization.Id)
	for role, want := range map[string]string{"member": "PERMISSION_DENIED", "admin": ""} {
		teammate := a.browser()
		teammate.signIn(role + "@example.com")
		a.join(role+"@example.com", id, role)
		_, err := teammate.renameAccount(account.Id, "By "+role)
		if want == "" {
			require.NoError(t, err)
		} else {
			require.Equal(t, want, explain(t, err).reason)
		}
	}

	blank := explain(t, second(owner.renameAccount(account.Id, "   ")))
	require.Equal(t, "FIELD_REQUIRED", blank.reason)
	require.Equal(t, "account.display_name", blank.metadata["field"], "the field path starts from the request")
	require.Equal(t, "TEXT_NOT_ONE_LINE", explain(t, second(owner.renameAccount(account.Id, "Gharnata\nCoffee"))).reason)
	require.Equal(t, "TEXT_TOO_LONG", explain(t, second(owner.renameAccount(account.Id, strings.Repeat("ق", 101)))).reason)
	require.Equal(t, "FIELD_PATTERN", explain(t, second(owner.renameAccount("acct_nope", "Gharnata"))).reason)
}
