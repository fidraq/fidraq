package payments

import (
	"bytes"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/fidraq/fidraq/khazina/internal/pkg/publicid"
)

var (
	testSecretKey = bytes.Repeat([]byte{7}, 32)
	testSecrets   = clientSecrets{key: testSecretKey}
)

func TestAClientSecretOpensOnlyItsOwnSession(t *testing.T) {
	id := uuid.New()
	secret := testSecrets.For(id)

	got, ok := testSecrets.Session(secret)
	require.True(t, ok)
	assert.Equal(t, id, got)
	assert.True(t, strings.HasPrefix(secret, publicid.Encode(publicid.Session, id)+"_secret_"))

	other := publicid.Encode(publicid.Session, uuid.New())
	_, mac, _ := strings.Cut(secret, "_secret_")
	for name, forged := range map[string]string{
		"bare session id":         publicid.Encode(publicid.Session, id),
		"another session's id":    other + "_secret_" + mac,
		"empty mac":               publicid.Encode(publicid.Session, id) + "_secret_",
		"changed mac":             secret[:len(secret)-1] + flip(secret[len(secret)-1]),
		"signed with another key": clientSecrets{key: bytes.Repeat([]byte{8}, 32)}.For(id),
	} {
		_, ok := testSecrets.Session(forged)
		assert.False(t, ok, name)
	}
}

func TestTheClientSecretKeyMustBeLongEnough(t *testing.T) {
	_, err := newClientSecrets(make([]byte, 31))
	require.Error(t, err)
	_, err = newClientSecrets(make([]byte, 32))
	require.NoError(t, err)
}

func flip(c byte) string {
	if c == 'A' {
		return "B"
	}
	return "A"
}
