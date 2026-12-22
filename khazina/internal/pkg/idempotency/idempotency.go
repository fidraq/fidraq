package idempotency

import "github.com/google/uuid"

func Key(raw string) (uuid.UUID, bool) {
	id, err := uuid.Parse(raw)
	if err != nil || id.Version() != 4 || len(raw) != len(id.String()) {
		return uuid.Nil, false
	}
	return id, true
}
