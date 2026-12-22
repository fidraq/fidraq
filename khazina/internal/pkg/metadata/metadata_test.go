package metadata

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNoMetadataIsStoredAsAnEmptyObject(t *testing.T) {
	var none Metadata
	raw, err := json.Marshal(none)
	require.NoError(t, err)
	require.JSONEq(t, `{}`, string(raw))

	raw, err = json.Marshal(Metadata{"order": "1042"})
	require.NoError(t, err)
	require.JSONEq(t, `{"order":"1042"}`, string(raw))
}
