package crypto

import (
	"crypto/rand"
	"testing"

	"github.com/stretchr/testify/require"
)

func key(t *testing.T) []byte {
	t.Helper()
	k := make([]byte, 32)
	_, err := rand.Read(k)
	require.NoError(t, err)
	return k
}

func TestBoundCiphertextOpensOnlyForTheSameBinding(t *testing.T) {
	k := key(t)

	sealed, err := EncryptBound([]byte("pw"), k, []byte("gateway-a"))
	require.NoError(t, err)

	plain, err := DecryptBound(sealed, k, []byte("gateway-a"))
	require.NoError(t, err)
	require.Equal(t, "pw", string(plain))
	_, err = DecryptBound(sealed, k, []byte("gateway-b"))
	require.Error(t, err)
	_, err = DecryptBound(sealed, key(t), []byte("gateway-a"))
	require.Error(t, err, "another key")
}

func TestATamperedCiphertextDoesNotOpen(t *testing.T) {
	k := key(t)
	sealed, err := EncryptBound([]byte("pw"), k, []byte("gateway-a"))
	require.NoError(t, err)

	sealed[len(sealed)-1] ^= 1

	_, err = DecryptBound(sealed, k, []byte("gateway-a"))
	require.Error(t, err)
}

func TestKeysMustBe32Bytes(t *testing.T) {
	_, err := EncryptBound([]byte("pw"), []byte("short"), nil)
	require.ErrorIs(t, err, ErrInvalidKey)
	_, err = DecryptBound([]byte("anything at all here"), []byte("short"), nil)
	require.ErrorIs(t, err, ErrInvalidKey)
}

func TestACiphertextShorterThanItsNonceIsRefused(t *testing.T) {
	_, err := DecryptBound([]byte("short"), key(t), nil)
	require.ErrorIs(t, err, ErrInvalidCiphertext)
}

func TestEverySealUsesAFreshNonce(t *testing.T) {
	k := key(t)
	first, err := EncryptBound([]byte("pw"), k, nil)
	require.NoError(t, err)
	second, err := EncryptBound([]byte("pw"), k, nil)
	require.NoError(t, err)

	require.NotEqual(t, first[:12], second[:12])
}
