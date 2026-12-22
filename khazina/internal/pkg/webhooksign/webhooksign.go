package webhooksign

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

const (
	secretPrefix = "whsec_"
	secretBytes  = 32
	version      = "v1"
	Tolerance    = 5 * time.Minute
)

var (
	ErrSecretInvalid    = errors.New("the signing secret is not whsec_ followed by base64")
	ErrSignatureInvalid = errors.New("no signature matches")
	ErrTooOld           = errors.New("the timestamp is outside the tolerance")
)

type Headers struct {
	ID        string
	Timestamp string
	Signature string
}

func NewSecret() (string, error) {
	key := make([]byte, secretBytes)
	if _, err := rand.Read(key); err != nil {
		return "", fmt.Errorf("read random bytes: %w", err)
	}
	return secretPrefix + base64.StdEncoding.EncodeToString(key), nil
}

func Sign(secret, id string, at time.Time, body []byte) (Headers, error) {
	key, err := keyOf(secret)
	if err != nil {
		return Headers{}, err
	}
	timestamp := strconv.FormatInt(at.Unix(), 10)
	return Headers{ID: id, Timestamp: timestamp, Signature: version + "," + signature(key, id, timestamp, body)}, nil
}

func Verify(secret string, h Headers, body []byte, now time.Time) error {
	key, err := keyOf(secret)
	if err != nil {
		return err
	}
	seconds, err := strconv.ParseInt(h.Timestamp, 10, 64)
	if err != nil {
		return ErrSignatureInvalid
	}
	if d := now.Sub(time.Unix(seconds, 0)); d > Tolerance || d < -Tolerance {
		return ErrTooOld
	}
	want := []byte(signature(key, h.ID, h.Timestamp, body))
	for _, part := range strings.Fields(h.Signature) {
		v, sig, ok := strings.Cut(part, ",")
		if ok && v == version && hmac.Equal([]byte(sig), want) {
			return nil
		}
	}
	return ErrSignatureInvalid
}

func keyOf(secret string) ([]byte, error) {
	encoded, ok := strings.CutPrefix(secret, secretPrefix)
	if !ok {
		return nil, ErrSecretInvalid
	}
	key, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(key) == 0 {
		return nil, ErrSecretInvalid
	}
	return key, nil
}

func signature(key []byte, id, timestamp string, body []byte) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(id + "." + timestamp + "."))
	mac.Write(body)
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}
