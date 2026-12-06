package identity

import "context"

type AuthService interface {
	InitiateAuth(ctx context.Context, r InitiateAuthRequest) (*InitiateAuthResponse, error)
	CompleteAuth(ctx context.Context, r CompleteAuthRequest) (*CompleteAuthResponse, error)
	RefreshToken(ctx context.Context, r RefreshTokenRequest) (*RefreshTokenResponse, error)
	Logout(ctx context.Context, r LogoutRequest) (*LogoutResponse, error)
}

type OrganizationService interface {
	ListForUser(ctx context.Context, r ListOrganizationsForUserRequest) (*ListOrganizationsForUserResponse, error)
}

var (
	_ AuthService         = (*Auth)(nil)
	_ OrganizationService = (*Organizations)(nil)
)
