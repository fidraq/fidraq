package identity

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/fidraq/fidraq/khazina/internal/identity/store"
	"github.com/fidraq/fidraq/khazina/internal/pkg/publicid"
)

const PublishableKeyMark = "pk_"

var publishablePrefixes = map[store.Environment]string{
	store.EnvironmentTest: PublishableKeyMark + "test_",
	store.EnvironmentLive: PublishableKeyMark + "live_",
}

var ErrPublishableKeyInvalid = errors.New("the publishable key is malformed or was copied wrong")

type PublishableKey struct {
	AccountID   uuid.UUID
	Environment store.Environment
}

type PublishableKeyRequest struct {
	UserID      uuid.UUID
	AccountID   uuid.UUID
	Environment store.Environment
}

func (k *APIKeys) Publishable(ctx context.Context, r PublishableKeyRequest) (string, error) {
	if err := manager(ctx, k.queries, r.AccountID, r.UserID); err != nil {
		return "", err
	}
	return EncodePublishableKey(PublishableKey{AccountID: r.AccountID, Environment: r.Environment})
}

func EncodePublishableKey(k PublishableKey) (string, error) {
	prefix, ok := publishablePrefixes[k.Environment]
	if !ok {
		return "", fmt.Errorf("unknown environment %q", k.Environment)
	}
	body := prefix + strings.TrimPrefix(publicid.Encode(publicid.Account, k.AccountID), string(publicid.Account))
	return body + checksum(body), nil
}

func DecodePublishableKey(key string) (PublishableKey, error) {
	for env, prefix := range publishablePrefixes {
		rest, ok := strings.CutPrefix(key, prefix)
		if !ok {
			continue
		}
		if len(rest) <= secretChecksum {
			return PublishableKey{}, ErrPublishableKeyInvalid
		}
		body := key[:len(key)-secretChecksum]
		if checksum(body) != key[len(body):] {
			return PublishableKey{}, ErrPublishableKeyInvalid
		}
		accountID, err := publicid.Decode(publicid.Account, string(publicid.Account)+body[len(prefix):])
		if err != nil {
			return PublishableKey{}, ErrPublishableKeyInvalid
		}
		return PublishableKey{AccountID: accountID, Environment: env}, nil
	}
	return PublishableKey{}, ErrPublishableKeyInvalid
}
