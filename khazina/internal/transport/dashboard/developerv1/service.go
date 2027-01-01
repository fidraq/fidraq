package developerv1

import (
	"context"
	"errors"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/fidraq/fidraq/khazina/internal/identity"
	"github.com/fidraq/fidraq/khazina/internal/identity/store"
	fidraqcontext "github.com/fidraq/fidraq/khazina/internal/pkg/context"
	"github.com/fidraq/fidraq/khazina/internal/pkg/publicid"
	"github.com/fidraq/fidraq/khazina/internal/pkg/reason"
	"github.com/fidraq/fidraq/khazina/internal/transport/apierr"
	developerpbv1 "github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/dashboard/developer/v1"
	"github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/dashboard/developer/v1/developerv1connect"
	"github.com/fidraq/fidraq/khazina/internal/transport/rpc"
)

var environments = map[store.Environment]developerpbv1.Environment{
	store.EnvironmentTest: developerpbv1.Environment_TEST,
	store.EnvironmentLive: developerpbv1.Environment_LIVE,
}

type APIKeyService interface {
	Create(ctx context.Context, r identity.CreateAPIKeyRequest) (identity.APIKey, string, error)
	List(ctx context.Context, r identity.ListAPIKeysRequest) ([]identity.APIKey, error)
	Revoke(ctx context.Context, r identity.RevokeAPIKeyRequest) error
	Publishable(ctx context.Context, r identity.PublishableKeyRequest) (string, error)
}

type service struct {
	keys APIKeyService
}

func New(keys APIKeyService) developerv1connect.ApiKeyServiceHandler {
	return &service{keys: keys}
}

func (s *service) CreateApiKey(ctx context.Context, r *developerpbv1.CreateApiKeyRequest) (*developerpbv1.ApiKey, error) {
	userID, err := fidraqcontext.UserID(ctx)
	if err != nil {
		return nil, apierr.New(ctx, connect.CodeUnauthenticated, reason.SignInAgain)
	}
	accountID, err := rpc.Decode(ctx, publicid.Account, r.AccountId)
	if err != nil {
		return nil, err
	}
	env, err := rpc.Reverse(ctx, environments, r.Environment, "environment")
	if err != nil {
		return nil, err
	}
	key, secret, err := s.keys.Create(ctx, identity.CreateAPIKeyRequest{UserID: userID, AccountID: accountID, Environment: env, Name: r.DisplayName})
	if err != nil {
		return nil, keyError(ctx, err)
	}
	out, err := toAPIKey(key)
	if err != nil {
		return nil, apierr.From(ctx, err)
	}
	out.Secret = secret
	return out, nil
}

func (s *service) ListApiKeys(ctx context.Context, r *developerpbv1.ListApiKeysRequest) (*developerpbv1.ListApiKeysResponse, error) {
	userID, err := fidraqcontext.UserID(ctx)
	if err != nil {
		return nil, apierr.New(ctx, connect.CodeUnauthenticated, reason.SignInAgain)
	}
	accountID, err := rpc.Decode(ctx, publicid.Account, r.AccountId)
	if err != nil {
		return nil, err
	}
	env, err := rpc.Reverse(ctx, environments, r.Environment, "environment")
	if err != nil {
		return nil, err
	}
	keys, err := s.keys.List(ctx, identity.ListAPIKeysRequest{UserID: userID, AccountID: accountID, Environment: env})
	if err != nil {
		return nil, keyError(ctx, err)
	}
	out := &developerpbv1.ListApiKeysResponse{ApiKeys: make([]*developerpbv1.ApiKey, 0, len(keys))}
	for _, key := range keys {
		mapped, err := toAPIKey(key)
		if err != nil {
			return nil, apierr.From(ctx, err)
		}
		out.ApiKeys = append(out.ApiKeys, mapped)
	}
	return out, nil
}

func (s *service) GetPublishableKey(ctx context.Context, r *developerpbv1.GetPublishableKeyRequest) (*developerpbv1.PublishableKey, error) {
	userID, err := fidraqcontext.UserID(ctx)
	if err != nil {
		return nil, apierr.New(ctx, connect.CodeUnauthenticated, reason.SignInAgain)
	}
	accountID, err := rpc.Decode(ctx, publicid.Account, r.AccountId)
	if err != nil {
		return nil, err
	}
	env, err := rpc.Reverse(ctx, environments, r.Environment, "environment")
	if err != nil {
		return nil, err
	}
	key, err := s.keys.Publishable(ctx, identity.PublishableKeyRequest{UserID: userID, AccountID: accountID, Environment: env})
	if err != nil {
		return nil, keyError(ctx, err)
	}
	return &developerpbv1.PublishableKey{Key: key, Environment: r.Environment}, nil
}

func (s *service) DeleteApiKey(ctx context.Context, r *developerpbv1.DeleteApiKeyRequest) (*emptypb.Empty, error) {
	userID, err := fidraqcontext.UserID(ctx)
	if err != nil {
		return nil, apierr.New(ctx, connect.CodeUnauthenticated, reason.SignInAgain)
	}
	keyID, err := rpc.Decode(ctx, publicid.APIKey, r.ApiKeyId)
	if err != nil {
		return nil, err
	}
	if err := s.keys.Revoke(ctx, identity.RevokeAPIKeyRequest{UserID: userID, KeyID: keyID}); err != nil {
		return nil, keyError(ctx, err)
	}
	return &emptypb.Empty{}, nil
}

func keyError(ctx context.Context, err error) error {
	switch {
	case errors.Is(err, identity.ErrAccountNotFound), errors.Is(err, identity.ErrAPIKeyNotFound):
		return apierr.New(ctx, connect.CodeNotFound, reason.NotFound)
	case errors.Is(err, identity.ErrNotAllowed):
		return apierr.New(ctx, connect.CodePermissionDenied, reason.RoleNotAllowed)
	case errors.Is(err, identity.ErrTooManyAPIKeys):
		return apierr.New(ctx, connect.CodeFailedPrecondition, reason.APIKeysExhausted)
	default:
		return apierr.From(ctx, err)
	}
}

func toAPIKey(k identity.APIKey) (*developerpbv1.ApiKey, error) {
	env, err := rpc.Mapped(environments, k.Environment)
	if err != nil {
		return nil, err
	}
	out := &developerpbv1.ApiKey{
		Id:          publicid.Encode(publicid.APIKey, k.ID),
		DisplayName: k.Name,
		Environment: env,
		SecretHint:  k.SecretHint,
		Creator:     &developerpbv1.Creator{DisplayName: k.CreatorName, Email: k.CreatorEmail},
		CreateTime:  timestamppb.New(k.CreatedAt),
	}
	if k.LastUsedAt != nil {
		out.LastUseTime = timestamppb.New(*k.LastUsedAt)
	}
	return out, nil
}
