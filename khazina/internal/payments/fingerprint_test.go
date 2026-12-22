package payments

import (
	"encoding/hex"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/fidraq/fidraq/khazina/internal/payments/store"
	"github.com/fidraq/fidraq/khazina/internal/pkg/metadata"
	"github.com/fidraq/fidraq/khazina/internal/pkg/money"
)

func TestASessionsFingerprintNeverChangesBetweenReleases(t *testing.T) {
	in := sessionInput{
		Amount:      money.MinorAmount(4250),
		Currency:    money.Currency("BHD"),
		Description: "Order 1042",
		Lifetime:    time.Hour,
		UIMode:      store.CheckoutUiModeHostedPage,
		Metadata:    metadata.Metadata{"order_id": "1042"},
	}
	hash, err := in.fingerprint()
	require.NoError(t, err)
	require.Equal(t, pinnedSessionFingerprint, hex.EncodeToString(hash), "an idempotency key sent before a deploy must still match after it; keep old fields and their names, and add new ones only as omitempty")

	none := in
	none.Metadata = nil
	empty := in
	empty.Metadata = metadata.Metadata{}
	a, err := none.fingerprint()
	require.NoError(t, err)
	b, err := empty.fingerprint()
	require.NoError(t, err)
	require.Equal(t, a, b, "no metadata and empty metadata are the same request")
}

const pinnedSessionFingerprint = "f6bfb956f463f5e5953f560b6ff74e83781150e257c7a4bf9e84f61a20a906c2"
