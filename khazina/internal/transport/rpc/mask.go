package rpc

import (
	"context"
	"slices"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	"github.com/fidraq/fidraq/khazina/internal/pkg/reason"
	"github.com/fidraq/fidraq/khazina/internal/transport/apierr"
)

const wholeResource = "*"

func Mask(ctx context.Context, mask *fieldmaskpb.FieldMask, updatable []string, set []string) (map[string]bool, error) {
	paths := mask.GetPaths()
	if len(paths) == 0 {
		paths = set
	}
	out := make(map[string]bool, len(paths))
	for _, p := range paths {
		switch {
		case p == wholeResource:
			for _, u := range updatable {
				out[u] = true
			}
		case slices.Contains(updatable, p):
			out[p] = true
		default:
			return nil, apierr.New(ctx, connect.CodeInvalidArgument, reason.UpdateMaskInvalid, reason.Params{"path": p})
		}
	}
	return out, nil
}
