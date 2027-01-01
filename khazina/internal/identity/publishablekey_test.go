package identity

import (
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/fidraq/fidraq/khazina/internal/identity/store"
)

const base62Alphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

var knownAccount = uuid.MustParse("6f1b8f8e-3c1f-4f5e-9b0c-5d6c7e8f9a0b")

func mustEncode(t *testing.T, id uuid.UUID, env store.Environment) string {
	t.Helper()
	key, err := EncodePublishableKey(PublishableKey{AccountID: id, Environment: env})
	require.NoError(t, err)
	return key
}

func TestAPublishableKeyNamesItsAccountAndMode(t *testing.T) {
	for _, id := range []uuid.UUID{uuid.Nil, uuid.Max, knownAccount, uuid.New(), uuid.New()} {
		for env, prefix := range map[store.Environment]string{store.EnvironmentTest: "pk_test_", store.EnvironmentLive: "pk_live_"} {
			key := mustEncode(t, id, env)
			require.Len(t, key, 36)
			require.True(t, strings.HasPrefix(key, prefix), key)
			require.Regexp(t, `^pk_(test|live)_[0-9A-Za-z]{28}$`, key)
			back, err := DecodePublishableKey(key)
			require.NoError(t, err)
			require.Equal(t, PublishableKey{AccountID: id, Environment: env}, back)
		}
	}
}

func TestAPublishableKeyIsTheSameEveryTime(t *testing.T) {
	require.Equal(t, "pk_test_3Nek6Og6M3QlxPbL3wAvEJ2MIHCO", mustEncode(t, knownAccount, store.EnvironmentTest))
	require.Equal(t, "pk_live_3Nek6Og6M3QlxPbL3wAvEJ3aS0Mo", mustEncode(t, knownAccount, store.EnvironmentLive))
	require.Equal(t, "pk_test_0000000000000000000000", mustEncode(t, uuid.Nil, store.EnvironmentTest)[:30], "the body is the account id without acct_")
}

func TestAPublishableKeyNeedsAKnownMode(t *testing.T) {
	_, err := EncodePublishableKey(PublishableKey{AccountID: knownAccount, Environment: "staging"})
	require.Error(t, err)
}

func TestTheChecksumCatchesEveryMistypedCharacter(t *testing.T) {
	key := mustEncode(t, knownAccount, store.EnvironmentTest)
	for i := len("pk_test_"); i < len(key); i++ {
		for _, c := range []byte(base62Alphabet) {
			if c == key[i] {
				continue
			}
			typo := key[:i] + string(c) + key[i+1:]
			_, err := DecodePublishableKey(typo)
			require.ErrorIs(t, err, ErrPublishableKeyInvalid, typo)
		}
	}
}

func TestTheChecksumCatchesTwoNeighboursSwapped(t *testing.T) {
	for _, id := range []uuid.UUID{knownAccount, uuid.New(), uuid.New(), uuid.New()} {
		key := mustEncode(t, id, store.EnvironmentLive)
		for i := len("pk_live_"); i < len(key)-1; i++ {
			if key[i] == key[i+1] {
				continue
			}
			swapped := key[:i] + string(key[i+1]) + string(key[i]) + key[i+2:]
			_, err := DecodePublishableKey(swapped)
			require.ErrorIs(t, err, ErrPublishableKeyInvalid, swapped)
		}
	}
}

func TestTheModeCannotBeChangedByHand(t *testing.T) {
	test := mustEncode(t, knownAccount, store.EnvironmentTest)
	_, err := DecodePublishableKey(strings.Replace(test, "pk_test_", "pk_live_", 1))
	require.ErrorIs(t, err, ErrPublishableKeyInvalid, "the checksum covers the prefix, so the live key has to be copied from the dashboard")
}

func TestDecodeRefusesWhatIsNotAPublishableKey(t *testing.T) {
	good := mustEncode(t, knownAccount, store.EnvironmentTest)
	secret, err := newKeySecret("sk_test_")
	require.NoError(t, err)
	tooLarge := "pk_test_zzzzzzzzzzzzzzzzzzzzzz"
	for name, key := range map[string]string{
		"empty":                          "",
		"only the prefix":                "pk_test_",
		"a prefix and a checksum":        "pk_test_" + checksum("pk_test_"),
		"no mode":                        "pk_" + good[len("pk_test_"):],
		"an unknown mode":                strings.Replace(good, "pk_test_", "pk_demo_", 1),
		"upper case prefix":              strings.Replace(good, "pk_test_", "PK_TEST_", 1),
		"one character short":            good[:len(good)-1],
		"one character long":             good + "0",
		"a space after it":               good + " ",
		"a character outside base62":     good[:10] + "-" + good[11:],
		"a secret key":                   secret,
		"the account id":                 "acct_" + good[len("pk_test_"):len(good)-6],
		"an id too large for 128 bits":   tooLarge + checksum(tooLarge),
		"a shorter body, right checksum": "pk_test_abc" + checksum("pk_test_abc"),
	} {
		_, err := DecodePublishableKey(key)
		require.ErrorIs(t, err, ErrPublishableKeyInvalid, name)
	}
}
