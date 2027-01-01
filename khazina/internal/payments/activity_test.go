package payments

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/fidraq/fidraq/khazina/internal/payments/gateway/gatewaytest"
	"github.com/fidraq/fidraq/khazina/internal/payments/store"
	"github.com/fidraq/fidraq/khazina/internal/pkg/money"
	"github.com/fidraq/fidraq/khazina/internal/pkg/reason"
)

func (s *shop) activity(now time.Time) *Activity {
	return &Activity{c: s.intents.c, now: func(context.Context) (time.Time, error) { return now, nil }}
}

func (s *shop) paidAt(amount string, at string) uuid.UUID {
	s.t.Helper()
	cs := s.session(func(r *CreateCheckoutSessionRequest) { r.Money.Amount = amount })
	require.Equal(s.t, store.PaymentAttemptStatusSucceeded, s.pay(cs, "tok-"+uuid.NewString(), gatewaytest.Approve).Status)
	_, err := s.db.Pool.Exec(s.ctx, "UPDATE payment_intents SET succeeded_at = $1 WHERE id = $2", at, cs.Intent.ID)
	require.NoError(s.t, err)
	return cs.Intent.ID
}

func hourly(entries map[int]money.MinorAmount) [hoursInDay]money.MinorAmount {
	var out [hoursInDay]money.MinorAmount
	for hour, amount := range entries {
		out[hour] = amount
	}
	return out
}

func TestTheSummaryCountsDaysAndHoursInTheViewersZone(t *testing.T) {
	s := newShop(t)
	s.paidAt("1.250", "2026-12-07T06:10:00Z")
	s.paidAt("2.000", "2026-12-06T22:05:00Z")
	s.paidAt("1.250", "2026-12-06T20:50:00Z")
	s.paidAt("1.250", "2026-12-05T20:59:00Z")
	now := time.Date(2026, 12, 7, 9, 40, 0, 0, time.UTC)

	bahrain, err := s.activity(now).Summary(s.asUser(), ActivitySummaryRequest{AccountID: s.account.ID, Environment: store.EnvironmentTest, TimeZone: "Asia/Bahrain"})
	require.NoError(t, err)
	require.Equal(t, "Asia/Bahrain", bahrain.TimeZone)
	require.Equal(t, time.Date(2026, 12, 6, 21, 0, 0, 0, time.UTC), bahrain.TodayStart.UTC())
	require.Equal(t, time.Date(2026, 12, 5, 21, 0, 0, 0, time.UTC), bahrain.YesterdayStart.UTC())
	require.Len(t, bahrain.Currencies, 1)
	bhd := bahrain.Currencies[0]
	require.Equal(t, money.Currency("BHD"), bhd.Currency)
	require.Equal(t, money.MinorAmount(3250), bhd.Today, "09:10 and 01:05 in Bahrain are today")
	require.Equal(t, 2, bhd.TodayCount)
	require.Equal(t, hourly(map[int]money.MinorAmount{1: 2000, 9: 1250}), bhd.TodayHours)
	require.Equal(t, money.MinorAmount(1250), bhd.Yesterday, "23:50 is yesterday; the day before yesterday is left out")
	require.Equal(t, 1, bhd.YesterdayCount)
	require.Equal(t, hourly(map[int]money.MinorAmount{23: 1250}), bhd.YesterdayHours)

	kolkata, err := s.activity(now).Summary(s.asUser(), ActivitySummaryRequest{AccountID: s.account.ID, Environment: store.EnvironmentTest, TimeZone: "Asia/Kolkata"})
	require.NoError(t, err)
	ist := kolkata.Currencies[0]
	require.Equal(t, money.MinorAmount(4500), ist.Today, "a half-hour zone moves the 20:50 UTC payment into today")
	require.Equal(t, hourly(map[int]money.MinorAmount{2: 1250, 3: 2000, 11: 1250}), ist.TodayHours)
	require.Equal(t, money.MinorAmount(1250), ist.Yesterday)
	require.Equal(t, hourly(map[int]money.MinorAmount{2: 1250}), ist.YesterdayHours)
}

func TestTheSummaryHandlesTheDayTheClocksChange(t *testing.T) {
	s := newShop(t)
	s.paidAt("1.000", "2026-03-08T06:30:00Z")
	s.paidAt("2.000", "2026-03-08T08:30:00Z")
	now := time.Date(2026, 3, 8, 15, 0, 0, 0, time.UTC)

	got, err := s.activity(now).Summary(s.asUser(), ActivitySummaryRequest{AccountID: s.account.ID, Environment: store.EnvironmentTest, TimeZone: "America/New_York"})
	require.NoError(t, err)
	require.Equal(t, time.Date(2026, 3, 8, 5, 0, 0, 0, time.UTC), got.TodayStart.UTC())
	require.Equal(t, time.Date(2026, 3, 7, 5, 0, 0, 0, time.UTC), got.YesterdayStart.UTC())
	require.Equal(t, hourly(map[int]money.MinorAmount{1: 1000, 4: 2000}), got.Currencies[0].TodayHours, "after 02:00 the clock jumps to 03:00, so 08:30 UTC is 04:30")
}

func TestTheSummaryRefusesWhatItCannotCount(t *testing.T) {
	s := newShop(t)
	now, err := s.q.Now(s.ctx)
	require.NoError(t, err)
	for _, zone := range []string{"", "Local", "Mars/Olympus", "../etc/passwd"} {
		_, err := s.activity(now).Summary(s.asUser(), ActivitySummaryRequest{AccountID: s.account.ID, Environment: store.EnvironmentTest, TimeZone: zone})
		requireReason(t, err, reason.TimeZoneUnknown)
	}
	other, _ := s.seed.AccountWithOwner()
	_, err = s.activity(now).Summary(s.asUser(), ActivitySummaryRequest{AccountID: other.ID, Environment: store.EnvironmentTest, TimeZone: "UTC"})
	require.ErrorIs(t, err, ErrNotFound, "another account's numbers stay hidden")
	s.paidAt("5.000", now.UTC().Format(time.RFC3339))
	live, err := s.activity(now).Summary(s.asUser(), ActivitySummaryRequest{AccountID: s.account.ID, Environment: store.EnvironmentLive, TimeZone: "UTC"})
	require.NoError(t, err)
	require.Empty(t, live.Currencies, "test payments never show in live")
}

func TestTheListFindsPaymentsByEmailAndAmount(t *testing.T) {
	s := newShop(t)
	locked := s.session(func(r *CreateCheckoutSessionRequest) {
		r.Customer.Email = "Abualbaqa.alrundi@Example.com"
		r.Money = Money{Amount: "12.500", Currency: "BHD"}
	})
	typed := s.session(func(r *CreateCheckoutSessionRequest) { r.Money = Money{Amount: "3.000", Currency: "BHD"} })
	r := s.attemptRequest(typed, "tok-typed")
	r.Customer.Email = "abualbaqa.alrundi@example.com"
	s.fake.WillForToken("tok-typed", gatewaytest.Decline)
	_, err := s.intents.CreateAttempt(s.asCustomer(typed), r)
	require.NoError(t, err)
	stranger := s.session(func(r *CreateCheckoutSessionRequest) {
		r.Customer.Email = "omar@example.com"
		r.Money = Money{Amount: "12.500", Currency: "BHD"}
	})

	require.ElementsMatch(t, []uuid.UUID{locked.Intent.ID, typed.Intent.ID}, s.listed(ListPaymentIntentsRequest{PayerEmail: " ABUALBAQA.ALRUNDI@example.com "}), "the email on the checkout and the one typed while paying, case ignored")
	require.ElementsMatch(t, []uuid.UUID{locked.Intent.ID, stranger.Intent.ID}, s.listed(ListPaymentIntentsRequest{Amount: "12.5", Currency: "BHD"}))
	require.Equal(t, []uuid.UUID{locked.Intent.ID}, s.listed(ListPaymentIntentsRequest{Amount: "12.500", Currency: "BHD", PayerEmail: "abualbaqa.alrundi@example.com"}))
	require.Len(t, s.listed(ListPaymentIntentsRequest{Currency: "BHD"}), 3, "every session here is in BHD")
	live, err := s.intents.List(s.asUser(), ListPaymentIntentsRequest{AccountID: s.account.ID, Environment: store.EnvironmentLive, PayerEmail: "abualbaqa.alrundi@example.com"})
	require.NoError(t, err)
	require.Empty(t, live.Items, "test payments never match a live search")

	for _, bad := range []struct {
		request ListPaymentIntentsRequest
		reason  reason.Reason
	}{
		{ListPaymentIntentsRequest{Amount: "1.000"}, reason.FieldRequired},
		{ListPaymentIntentsRequest{Amount: "1.0001", Currency: "BHD"}, reason.AmountTooPrecise},
		{ListPaymentIntentsRequest{Currency: "XAU"}, reason.CurrencyUnknown},
		{ListPaymentIntentsRequest{PayerEmail: "a@b.c\nx"}, reason.TextNotOneLine},
	} {
		bad.request.AccountID, bad.request.Environment = s.account.ID, store.EnvironmentTest
		_, err := s.intents.List(s.asUser(), bad.request)
		requireReason(t, err, bad.reason)
	}
}

func TestTheAttentionListAndTheHomeCountAgree(t *testing.T) {
	s := newShop(t)
	declined := s.session()
	s.pay(declined, "tok-declined", gatewaytest.Decline)
	retried := s.session()
	s.pay(retried, "tok-first", gatewaytest.Decline)
	s.pay(retried, "tok-second", gatewaytest.Approve)
	s.session()
	stuck := s.session()
	s.exec("UPDATE payment_intents SET status = 'processing', updated_at = now() - interval '1 hour' WHERE id = $1", stuck.Intent.ID)
	waiting := s.session()
	s.exec("UPDATE payment_intents SET status = 'processing', updated_at = now() - interval '5 minutes' WHERE id = $1", waiting.Intent.ID)
	old := s.session()
	s.pay(old, "tok-old", gatewaytest.Decline)
	s.exec("UPDATE payment_intents SET created_at = now() - interval '2 days' WHERE id = $1", old.Intent.ID)
	lapsed := s.session()
	s.pay(lapsed, "tok-lapsed", gatewaytest.Decline)
	s.exec("UPDATE checkout_sessions SET expires_at = now() - interval '1 minute' WHERE id = $1", lapsed.ID)

	now, err := s.q.Now(s.ctx)
	require.NoError(t, err)
	summary, err := s.activity(now).Summary(s.asUser(), ActivitySummaryRequest{AccountID: s.account.ID, Environment: store.EnvironmentTest, TimeZone: "UTC"})
	require.NoError(t, err)
	listed := s.listed(ListPaymentIntentsRequest{NeedsAttention: true})

	require.ElementsMatch(t, []uuid.UUID{declined.Intent.ID, stuck.Intent.ID}, listed, "not the retried, untouched, briefly waiting, old, or lapsed ones")
	require.Equal(t, len(listed), summary.NeedsAttention, "Home counts exactly the payments the list shows")
	paged := s.listed(ListPaymentIntentsRequest{NeedsAttention: true, Page: Page{Size: 1}})
	require.Len(t, paged, 1)
}

func (s *shop) exec(sql string, args ...any) {
	s.t.Helper()
	_, err := s.db.Pool.Exec(s.ctx, sql, args...)
	require.NoError(s.t, err)
}

func (s *shop) listed(r ListPaymentIntentsRequest) []uuid.UUID {
	s.t.Helper()
	r.AccountID, r.Environment = s.account.ID, store.EnvironmentTest
	got, err := s.intents.List(s.asUser(), r)
	require.NoError(s.t, err)
	ids := make([]uuid.UUID, 0, len(got.Items))
	for _, p := range got.Items {
		ids = append(ids, p.ID)
	}
	return ids
}
