package mpgs

import (
	"crypto/subtle"
	"encoding/json"

	"github.com/google/uuid"

	"github.com/fidraq/fidraq/khazina/internal/payments/gateway"
)

const (
	SecretHeader       = "X-Notification-Secret"
	NotificationSecret = 32
)

type notification struct {
	Order struct {
		ID string `json:"id"`
	} `json:"order"`
}

func ReadNotification(header func(string) string, body []byte, secret string) (gateway.Notification, error) {
	notice := parse(body)
	sent := header(SecretHeader)
	if secret == "" || subtle.ConstantTimeCompare([]byte(sent), []byte(secret)) != 1 {
		return notice, gateway.ErrNotificationRefused
	}
	return notice, nil
}

func parse(body []byte) gateway.Notification {
	var n notification
	if json.Unmarshal(body, &n) != nil {
		return gateway.Notification{}
	}
	id, err := uuid.Parse(n.Order.ID)
	if err != nil {
		return gateway.Notification{}
	}
	return gateway.Notification{AttemptID: id, Ours: true}
}
