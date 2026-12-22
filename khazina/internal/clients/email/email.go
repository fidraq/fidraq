package email

import (
	"context"
)

type Emailer interface {
	Send(ctx context.Context, to string, email Template) error
}
