package payments

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/fidraq/fidraq/khazina/internal/payments/store"
)

func TestTheGatewayIsToldWhereToSendUpdatesOnlyWhenTheyCanArriveAndBeChecked(t *testing.T) {
	sealed := store.Gateway{ID: uuid.New(), NotificationSecret: []byte("sealed")}
	for apiURL, want := range map[string]bool{
		"https://api.fidraq.com":   true,
		"https://api.fidraq.com/":  true,
		"http://api.fidraq.com":    false,
		"https://localhost:8080":   false,
		"https://10.0.0.7":         false,
		"https://khazina.internal": false,
		"https://khazina":          false,
		"":                         false,
	} {
		a, err := NewAdapters(AdaptersConfig{EncryptionKey: make([]byte, 32), APIURL: apiURL})
		require.NoError(t, err)
		got := a.notificationURL(sealed)
		if want {
			require.Equal(t, "https://api.fidraq.com"+NotificationPath(sealed.ID), got, apiURL)
		} else {
			require.Empty(t, got, apiURL)
		}
		require.Empty(t, a.notificationURL(store.Gateway{ID: sealed.ID}), "no secret, no address: %s", apiURL)
	}
}

func TestNotificationStates(t *testing.T) {
	now := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	ago := func(d time.Duration) *time.Time { at := now.Add(-d); return &at }
	id := uuid.New()
	secret := []byte("sealed")
	public := seen{now: now, reachable: true}
	for name, tc := range map[string]struct {
		row  store.Gateway
		s    seen
		want NotificationState
	}{
		"no public address and no secret":         {store.Gateway{ID: id}, seen{now: now}, NotificationsNeedPublicURL},
		"no secret":                               {store.Gateway{ID: id}, public, NotificationsNotSetUp},
		"no public address":                       {store.Gateway{ID: id, NotificationSecret: secret}, seen{now: now}, NotificationsNeedPublicURL},
		"nothing yet, a payment past the grace":   {store.Gateway{ID: id, NotificationSecret: secret}, seen{now: now, reachable: true, unanswered: map[uuid.UUID]time.Time{id: *ago(notificationGrace)}}, NotificationsMissing},
		"nothing yet":                             {store.Gateway{ID: id, NotificationSecret: secret}, public, NotificationsWaiting},
		"refused before any arrived":              {store.Gateway{ID: id, NotificationSecret: secret, NotificationRefusedAt: ago(time.Minute)}, public, NotificationsRefused},
		"refused after the last one":              {store.Gateway{ID: id, NotificationSecret: secret, NotificationReceivedAt: ago(time.Hour), NotificationRefusedAt: ago(time.Minute)}, public, NotificationsRefused},
		"arrived after a refusal":                 {store.Gateway{ID: id, NotificationSecret: secret, NotificationReceivedAt: ago(time.Minute), NotificationRefusedAt: ago(time.Hour)}, public, NotificationsReceiving},
		"quiet for a month":                       {store.Gateway{ID: id, NotificationSecret: secret, NotificationReceivedAt: ago(30 * 24 * time.Hour)}, public, NotificationsReceiving},
		"a payment still within the grace":        {store.Gateway{ID: id, NotificationSecret: secret, NotificationReceivedAt: ago(30 * 24 * time.Hour)}, seen{now: now, reachable: true, unanswered: map[uuid.UUID]time.Time{id: *ago(notificationGrace - time.Second)}}, NotificationsReceiving},
		"a payment past the grace with no update": {store.Gateway{ID: id, NotificationSecret: secret, NotificationReceivedAt: ago(30 * 24 * time.Hour)}, seen{now: now, reachable: true, unanswered: map[uuid.UUID]time.Time{id: *ago(notificationGrace)}}, NotificationsMissing},
	} {
		require.Equal(t, tc.want, notificationsOf(tc.row, tc.s).State, name)
	}
}
