package rpc

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/fidraq/fidraq/khazina/internal/payments"
)

func TestPageTokensKeepEveryMicrosecond(t *testing.T) {
	at := time.Date(2026, 1, 1, 10, 0, 0, 123456000, time.UTC)
	cursor := &payments.Cursor{At: at, ID: uuid.New()}

	page, err := PageOf(context.Background(), 10, TokenOf(cursor))

	require.NoError(t, err)
	require.True(t, at.Equal(page.Before.At))
	require.Equal(t, cursor.ID, page.Before.ID)
	require.Empty(t, TokenOf(nil))
	_, err = PageOf(context.Background(), 10, TokenOf(cursor)+"A")
	require.Error(t, err)
}
