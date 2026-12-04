package publicid

import (
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestRoundTrip(t *testing.T) {
	for _, id := range []uuid.UUID{uuid.Nil, uuid.Max, uuid.MustParse("6f1b8f8e-3c1f-4f5e-9b0c-5d6c7e8f9a0b"), uuid.New(), uuid.New()} {
		for _, p := range []Prefix{Intent, Session, Link, Attempt, Gateway} {
			s := Encode(p, id)
			require.Len(t, s, len(p)+encoded)
			back, err := Decode(p, s)
			require.NoError(t, err)
			require.Equal(t, id, back)
		}
	}
}

func TestKnownValues(t *testing.T) {
	require.Equal(t, "pi_0000000000000000000000", Encode(Intent, uuid.Nil))
	require.Equal(t, "cs_7n42DGM5Tflk9n8mt7Fhc7", Encode(Session, uuid.Max))
}

func TestDecodeRefuses(t *testing.T) {
	good := Encode(Attempt, uuid.New())
	for name, s := range map[string]string{
		"another prefix": strings.Replace(good, "att_", "pi_", 1),
		"no prefix":      strings.TrimPrefix(good, "att_"),
		"too short":      good[:len(good)-1],
		"too long":       good + "0",
		"bad character":  good[:len(good)-1] + "-",
		"empty":          "",
		"too large":      "att_zzzzzzzzzzzzzzzzzzzzzz",
		"plain uuid":     uuid.NewString(),
	} {
		_, err := Decode(Attempt, s)
		require.ErrorIs(t, err, ErrInvalid, name)
	}
}

func TestDistinctIDsStayDistinct(t *testing.T) {
	seen := map[string]bool{}
	for range 1000 {
		s := Encode(Session, uuid.New())
		require.False(t, seen[s])
		seen[s] = true
	}
}
