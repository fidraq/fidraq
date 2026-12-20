package gateway

import (
	"errors"

	"github.com/google/uuid"
)

var ErrNotificationRefused = errors.New("the notification does not carry the gateway's secret")

type Notification struct {
	AttemptID uuid.UUID
	Ours      bool
}
