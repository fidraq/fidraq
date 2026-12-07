package activityv1

import (
	"context"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/fidraq/fidraq/khazina/internal/payments"
	"github.com/fidraq/fidraq/khazina/internal/payments/store"
	"github.com/fidraq/fidraq/khazina/internal/pkg/money"
	"github.com/fidraq/fidraq/khazina/internal/pkg/publicid"
	"github.com/fidraq/fidraq/khazina/internal/pkg/reason"
	"github.com/fidraq/fidraq/khazina/internal/transport/apierr"
	activitypbv1 "github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/dashboard/activity/v1"
	"github.com/fidraq/fidraq/khazina/internal/transport/proto/fidraq/dashboard/activity/v1/activityv1connect"
	"github.com/fidraq/fidraq/khazina/internal/transport/rpc"
)

var environments = map[store.Environment]activitypbv1.Environment{
	store.EnvironmentTest: activitypbv1.Environment_ENVIRONMENT_TEST,
	store.EnvironmentLive: activitypbv1.Environment_ENVIRONMENT_LIVE,
}

type service struct {
	activity payments.ActivityService
}

func New(activity payments.ActivityService) activityv1connect.ActivityServiceHandler {
	return &service{activity: activity}
}

func (s *service) GetActivitySummary(ctx context.Context, r *activitypbv1.GetActivitySummaryRequest) (*activitypbv1.ActivitySummary, error) {
	accountID, err := publicid.Decode(publicid.Account, r.AccountId)
	if err != nil {
		return nil, apierr.New(ctx, connect.CodeInvalidArgument, reason.FieldInvalid, reason.Params{"field": "account_id"})
	}
	env, err := rpc.Reverse(ctx, environments, r.Environment, "environment")
	if err != nil {
		return nil, err
	}
	summary, err := s.activity.Summary(ctx, payments.ActivitySummaryRequest{AccountID: accountID, Environment: env, TimeZone: r.TimeZone})
	if err != nil {
		return nil, apierr.From(ctx, err)
	}
	out := &activitypbv1.ActivitySummary{
		TimeZone:            summary.TimeZone,
		TodayStartTime:      timestamppb.New(summary.TodayStart),
		YesterdayStartTime:  timestamppb.New(summary.YesterdayStart),
		NeedsAttentionCount: int32(summary.NeedsAttention),
	}
	for _, c := range summary.Currencies {
		converted, err := toCurrency(c)
		if err != nil {
			return nil, apierr.From(ctx, err)
		}
		out.Currencies = append(out.Currencies, converted)
	}
	return out, nil
}

func toCurrency(c payments.CurrencyActivity) (*activitypbv1.CurrencyActivity, error) {
	today, err := c.Today.Format(c.Currency)
	if err != nil {
		return nil, err
	}
	yesterday, err := c.Yesterday.Format(c.Currency)
	if err != nil {
		return nil, err
	}
	todayHours, err := hours(c.TodayHours, c.Currency)
	if err != nil {
		return nil, err
	}
	yesterdayHours, err := hours(c.YesterdayHours, c.Currency)
	if err != nil {
		return nil, err
	}
	return &activitypbv1.CurrencyActivity{
		CurrencyCode:           string(c.Currency),
		TodayAmount:            today,
		YesterdayAmount:        yesterday,
		TodayCount:             int32(c.TodayCount),
		YesterdayCount:         int32(c.YesterdayCount),
		TodayHourlyAmounts:     todayHours,
		YesterdayHourlyAmounts: yesterdayHours,
	}, nil
}

func hours(amounts [24]money.MinorAmount, currency money.Currency) ([]string, error) {
	out := make([]string, 0, len(amounts))
	for _, a := range amounts {
		formatted, err := a.Format(currency)
		if err != nil {
			return nil, err
		}
		out = append(out, formatted)
	}
	return out, nil
}
