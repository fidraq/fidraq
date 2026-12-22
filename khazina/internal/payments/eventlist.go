package payments

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/fidraq/fidraq/khazina/internal/identity"
	"github.com/fidraq/fidraq/khazina/internal/payments/store"
	"github.com/fidraq/fidraq/khazina/internal/pkg/reason"
)

type GetEventRequest struct {
	ID          uuid.UUID
	AccountID   uuid.UUID
	Environment store.Environment
}

type ListEventsRequest struct {
	AccountID   uuid.UUID
	Environment store.Environment
	After       *uuid.UUID
	Size        int32
}

type EventPage struct {
	Events  []store.Event
	HasMore bool
}

type Events struct{ c *core }

func (e *Events) Get(ctx context.Context, r GetEventRequest) (store.Event, error) {
	if err := e.allow(ctx, r.AccountID, r.Environment); err != nil {
		return store.Event{}, err
	}
	row, err := e.c.queries.GetEventInScope(ctx, store.GetEventInScopeParams{ID: r.ID, AccountID: r.AccountID, Environment: r.Environment})
	if err != nil {
		return store.Event{}, notFound(err, "get event")
	}
	return row, nil
}

func (e *Events) List(ctx context.Context, r ListEventsRequest) (EventPage, error) {
	if err := e.allow(ctx, r.AccountID, r.Environment); err != nil {
		return EventPage{}, err
	}
	size, err := Page{Size: r.Size}.size()
	if err != nil {
		return EventPage{}, err
	}
	xmin, err := e.c.queries.SnapshotXmin(ctx)
	if err != nil {
		return EventPage{}, fmt.Errorf("read the snapshot: %w", err)
	}
	afterXact, afterSeq := pgtype.Uint64{Uint64: 0, Valid: true}, int64(0)
	if r.After != nil {
		last, err := e.c.queries.GetEventInScope(ctx, store.GetEventInScopeParams{ID: *r.After, AccountID: r.AccountID, Environment: r.Environment})
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return EventPage{}, conflict(reason.EventTooOld)
		case err != nil:
			return EventPage{}, fmt.Errorf("find the last event: %w", err)
		}
		afterXact, afterSeq = last.XactID, last.Seq
	}
	rows, err := e.c.queries.ListEventsAfter(ctx, store.ListEventsAfterParams{AccountID: r.AccountID, Environment: r.Environment, AfterXactID: afterXact, AfterSeq: afterSeq, Xmin: xmin, PageSize: size + 1})
	if err != nil {
		return EventPage{}, fmt.Errorf("list events: %w", err)
	}
	if len(rows) > int(size) {
		return EventPage{Events: rows[:size], HasMore: true}, nil
	}
	return EventPage{Events: rows}, nil
}

func (e *Events) allow(ctx context.Context, accountID uuid.UUID, env store.Environment) error {
	merchant, err := merchantFrom(ctx)
	if err != nil {
		return err
	}
	if err := validEnvironment(env); err != nil {
		return err
	}
	return e.c.requireAccount(ctx, merchant, accountID, env, identity.ViewPayments)
}
