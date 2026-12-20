package webhooksign

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const (
	specSecret    = "whsec_MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw"
	specID        = "msg_p5jXN8AQM9LWM0D4loKWxJek"
	specTimestamp = 1614265330
	specBody      = `{"test": 2432232314}`
	specSignature = "v1,g0hM9SsE+OTPJTGt/tmIKtSyZlE3uFJELVlNIOLJ1OE="
)

func TestTheSpecsExampleSignsTheSame(t *testing.T) {
	h, err := Sign(specSecret, specID, time.Unix(specTimestamp, 0), []byte(specBody))
	require.NoError(t, err)
	require.Equal(t, specSignature, h.Signature)
	require.Equal(t, "1614265330", h.Timestamp)
	require.NoError(t, Verify(specSecret, h, []byte(specBody), time.Unix(specTimestamp+60, 0)))
}

func TestVerifyRefusesTamperingAndOldMessages(t *testing.T) {
	at := time.Unix(specTimestamp, 0)
	h, err := Sign(specSecret, specID, at, []byte(specBody))
	require.NoError(t, err)

	require.ErrorIs(t, Verify(specSecret, h, []byte(`{"test": 1}`), at), ErrSignatureInvalid)
	other := h
	other.ID = "msg_other"
	require.ErrorIs(t, Verify(specSecret, other, []byte(specBody), at), ErrSignatureInvalid)
	require.ErrorIs(t, Verify(specSecret, h, []byte(specBody), at.Add(Tolerance+time.Second)), ErrTooOld)

	rotated := h
	rotated.Signature = "v1,bm90IGEgc2lnbmF0dXJl " + h.Signature
	require.NoError(t, Verify(specSecret, rotated, []byte(specBody), at), "one matching signature among several is enough, as during a secret change")
}

func TestNewSecretsHaveTheStandardShape(t *testing.T) {
	a, err := NewSecret()
	require.NoError(t, err)
	b, err := NewSecret()
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(a, "whsec_"))
	require.NotEqual(t, a, b)
	_, err = Sign(a, "evt_x", time.Now(), nil)
	require.NoError(t, err)
	_, err = Sign("sk_test_x", "evt_x", time.Now(), nil)
	require.ErrorIs(t, err, ErrSecretInvalid)
}
