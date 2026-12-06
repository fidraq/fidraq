package rpc

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	"github.com/fidraq/fidraq/khazina/internal/payments"
	"github.com/fidraq/fidraq/khazina/internal/pkg/reason"
	"github.com/fidraq/fidraq/khazina/internal/transport/apierr"
)

const tokenBytes = 8 + 16

func PageOf(ctx context.Context, size int32, token string) (payments.Page, error) {
	page := payments.Page{Size: size}
	if token == "" {
		return page, nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(raw) != tokenBytes {
		return payments.Page{}, apierr.New(ctx, connect.CodeInvalidArgument, reason.PageTokenInvalid)
	}
	id, err := uuid.FromBytes(raw[8:])
	if err != nil {
		return payments.Page{}, apierr.New(ctx, connect.CodeInvalidArgument, reason.PageTokenInvalid)
	}
	micros := int64(binary.BigEndian.Uint64(raw[:8]))
	page.Before = &payments.Cursor{At: time.UnixMicro(micros), ID: id}
	return page, nil
}

func TokenOf(next *payments.Cursor) string {
	if next == nil {
		return ""
	}
	raw := make([]byte, tokenBytes)
	binary.BigEndian.PutUint64(raw[:8], uint64(next.At.UnixMicro()))
	copy(raw[8:], next.ID[:])
	return base64.RawURLEncoding.EncodeToString(raw)
}
