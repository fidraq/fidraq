package payments

import (
	"slices"

	"github.com/fidraq/fidraq/khazina/internal/payments/store"
	"github.com/fidraq/fidraq/khazina/internal/pkg/reason"
)

const (
	created        = store.PaymentAttemptStatusCreated
	requiresAction = store.PaymentAttemptStatusRequiresAction
	processing     = store.PaymentAttemptStatusProcessing
	capturing      = store.PaymentAttemptStatusCapturing
	succeeded      = store.PaymentAttemptStatusSucceeded
	failed         = store.PaymentAttemptStatusFailed
	expired        = store.PaymentAttemptStatusExpired
	canceled       = store.PaymentAttemptStatusCanceled
)

var attemptMoves = map[store.PaymentAttemptStatus][]store.PaymentAttemptStatus{
	created:        {requiresAction, processing, capturing, failed, expired, canceled},
	requiresAction: {processing, capturing, failed, expired, canceled},
	processing:     {requiresAction, capturing, failed, expired, canceled},
	capturing:      {succeeded, failed},
}

func canMove(from, to store.PaymentAttemptStatus) bool {
	return slices.Contains(attemptMoves[from], to)
}

func isOpen(s store.PaymentAttemptStatus) bool {
	return s == created || s == requiresAction || s == processing
}

func isActive(s store.PaymentAttemptStatus) bool {
	return isOpen(s) || s == capturing
}

func isEnded(s store.PaymentAttemptStatus) bool {
	return s == failed || s == canceled || s == expired
}

func intentFollows(attempts []store.PaymentAttempt) store.PaymentIntentStatus {
	for _, a := range attempts {
		if a.Status == succeeded {
			return store.PaymentIntentStatusSucceeded
		}
	}
	for _, a := range attempts {
		switch a.Status {
		case requiresAction:
			return store.PaymentIntentStatusRequiresAction
		case created, processing, capturing:
			return store.PaymentIntentStatusProcessing
		}
	}
	return store.PaymentIntentStatusRequiresPaymentMethod
}

func intentIsFinal(s store.PaymentIntentStatus) bool {
	return s == store.PaymentIntentStatusSucceeded || s == store.PaymentIntentStatusCanceled
}

func intentClosed(s store.PaymentIntentStatus) *Error {
	if s == store.PaymentIntentStatusSucceeded {
		return conflict(reason.IntentPaid)
	}
	return conflict(reason.IntentCanceled)
}

func sessionClosed(s store.CheckoutSessionStatus) *Error {
	switch s {
	case store.CheckoutSessionStatusComplete:
		return conflict(reason.SessionComplete)
	case store.CheckoutSessionStatusExpired:
		return conflict(reason.SessionExpired)
	default:
		return conflict(reason.SessionCanceled)
	}
}
