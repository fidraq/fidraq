package identity

import (
	"context"
	"net/netip"

	"github.com/google/uuid"
)

type AuthService interface {
	StartEmailSignIn(ctx context.Context, address, previousBrowserSecret string) (*SignInStarted, error)
	VerifyEmailCode(ctx context.Context, network netip.Prefix, browserSecret, code, previousSessionSecret string) (*SignedIn, error)
	Authenticate(ctx context.Context, sessionSecret string) (Login, error)
	SignOut(ctx context.Context, sessionSecret string) error
}

type OrganizationService interface {
	ListForUser(ctx context.Context, r ListOrganizationsForUserRequest) (*ListOrganizationsForUserResponse, error)
	Create(ctx context.Context, r CreateOrganizationRequest) (uuid.UUID, error)
	Rename(ctx context.Context, r RenameOrganizationRequest) error
	RenameAccount(ctx context.Context, r RenameAccountRequest) error
	SetUserName(ctx context.Context, userID uuid.UUID, name string) (string, error)
}

var (
	_ AuthService         = (*Auth)(nil)
	_ OrganizationService = (*Organizations)(nil)
)
