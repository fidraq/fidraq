package lawh

import (
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

func mustRead(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("../brand/fonts/" + name)
	require.NoError(t, err)
	return b
}
