package payments

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/fidraq/fidraq/khazina/internal/identity"
	"github.com/fidraq/fidraq/khazina/internal/payments/store"
	"github.com/fidraq/fidraq/khazina/internal/pkg/money"
	"github.com/fidraq/fidraq/khazina/internal/pkg/reason"
)

const (
	attentionWindow = 24 * time.Hour
	waitingTooLong  = 30 * time.Minute
	hoursInDay      = 24
)

type (
	ActivitySummaryRequest struct {
		AccountID   uuid.UUID
		Environment store.Environment
		TimeZone    string
	}

	ActivitySummary struct {
		TimeZone       string
		TodayStart     time.Time
		YesterdayStart time.Time
		Currencies     []CurrencyActivity
		NeedsAttention int
	}

	CurrencyActivity struct {
		Currency       money.Currency
		Today          money.MinorAmount
		Yesterday      money.MinorAmount
		TodayCount     int
		YesterdayCount int
		TodayHours     [hoursInDay]money.MinorAmount
		YesterdayHours [hoursInDay]money.MinorAmount
	}
)

type Activity struct {
	c   *core
	now func(ctx context.Context) (time.Time, error)
}

func (a *Activity) Summary(ctx context.Context, r ActivitySummaryRequest) (*ActivitySummary, error) {
	merchant, err := merchantFrom(ctx)
	if err != nil {
		return nil, err
	}
	if err := validEnvironment(r.Environment); err != nil {
		return nil, err
	}
	zone, err := loadZone(r.TimeZone)
	if err != nil {
		return nil, err
	}
	if err := a.c.requireAccount(ctx, merchant, r.AccountID, r.Environment, identity.ViewPayments); err != nil {
		return nil, err
	}
	now, err := a.now(ctx)
	if err != nil {
		return nil, fmt.Errorf("read the time: %w", err)
	}
	local := now.In(zone)
	todayStart := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, zone)
	yesterdayStart := time.Date(local.Year(), local.Month(), local.Day()-1, 0, 0, 0, 0, zone)

	rows, err := a.c.queries.SumSucceededByQuarterHour(ctx, store.SumSucceededByQuarterHourParams{
		AccountID:   r.AccountID,
		Environment: r.Environment,
		FromTime:    yesterdayStart,
		ToTime:      now,
	})
	if err != nil {
		return nil, fmt.Errorf("sum succeeded payments: %w", err)
	}
	bounds := attentionBoundsAt(now)
	attention, err := a.c.queries.CountPaymentIntentsNeedingAttention(ctx, store.CountPaymentIntentsNeedingAttentionParams{
		AccountID:   r.AccountID,
		Environment: r.Environment,
		Since:       bounds.since,
		StuckBefore: bounds.stuckBefore,
		Now:         bounds.now,
	})
	if err != nil {
		return nil, fmt.Errorf("count payments needing attention: %w", err)
	}

	byCurrency := map[money.Currency]*CurrencyActivity{}
	for _, row := range rows {
		activity, ok := byCurrency[row.Currency]
		if !ok {
			activity = &CurrencyActivity{Currency: row.Currency}
			byCurrency[row.Currency] = activity
		}
		at := row.Bucket.In(zone)
		amount := money.MinorAmount(row.AmountMinor)
		if at.Before(todayStart) {
			activity.Yesterday += amount
			activity.YesterdayCount += int(row.Payments)
			activity.YesterdayHours[at.Hour()] += amount
		} else {
			activity.Today += amount
			activity.TodayCount += int(row.Payments)
			activity.TodayHours[at.Hour()] += amount
		}
	}
	currencies := make([]CurrencyActivity, 0, len(byCurrency))
	for _, activity := range byCurrency {
		currencies = append(currencies, *activity)
	}
	slices.SortFunc(currencies, func(x, y CurrencyActivity) int {
		return cmp.Or(cmp.Compare(y.TodayCount, x.TodayCount), cmp.Compare(y.YesterdayCount, x.YesterdayCount), cmp.Compare(x.Currency, y.Currency))
	})
	return &ActivitySummary{
		TimeZone:       zone.String(),
		TodayStart:     todayStart,
		YesterdayStart: yesterdayStart,
		Currencies:     currencies,
		NeedsAttention: int(attention),
	}, nil
}

func loadZone(name string) (*time.Location, error) {
	if name == "" || name == "Local" {
		return nil, invalid(reason.TimeZoneUnknown, reason.Params{"zone": name})
	}
	zone, err := time.LoadLocation(name)
	if err != nil {
		return nil, invalid(reason.TimeZoneUnknown, reason.Params{"zone": name})
	}
	return zone, nil
}

type attentionBounds struct {
	since       time.Time
	stuckBefore time.Time
	now         time.Time
}

func attentionBoundsAt(now time.Time) attentionBounds {
	return attentionBounds{since: now.Add(-attentionWindow), stuckBefore: now.Add(-waitingTooLong), now: now}
}
