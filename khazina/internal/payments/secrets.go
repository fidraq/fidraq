package payments

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"strings"

	"github.com/google/uuid"

	"github.com/fidraq/fidraq/khazina/internal/pkg/publicid"
)

const (
	secretSeparator = "_secret_"
	secretPurpose   = "fidraq checkout session client secret v1:"
	minSecretKey    = 32
)

type clientSecrets struct {
	key []byte
}

func newClientSecrets(key []byte) (clientSecrets, error) {
	if len(key) < minSecretKey {
		return clientSecrets{}, errors.New("the client secret key must be at least 32 bytes")
	}
	return clientSecrets{key: key}, nil
}

func (s clientSecrets) For(id uuid.UUID) string {
	return publicid.Encode(publicid.Session, id) + secretSeparator + s.mac(id)
}

func (s clientSecrets) Session(secret string) (uuid.UUID, bool) {
	public, mac, ok := strings.Cut(secret, secretSeparator)
	if !ok {
		return uuid.Nil, false
	}
	id, err := publicid.Decode(publicid.Session, public)
	if err != nil {
		return uuid.Nil, false
	}
	if subtle.ConstantTimeCompare([]byte(mac), []byte(s.mac(id))) != 1 {
		return uuid.Nil, false
	}
	return id, true
}

func (s clientSecrets) mac(id uuid.UUID) string {
	h := hmac.New(sha256.New, s.key)
	h.Write([]byte(secretPurpose))
	h.Write(id[:])
	return base64.RawURLEncoding.EncodeToString(h.Sum(nil))
}
