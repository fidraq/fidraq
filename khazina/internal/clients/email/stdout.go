package email

import (
	"context"

	"github.com/rs/zerolog/log"
)

type stdoutEmailer struct{}

func (e *stdoutEmailer) Send(ctx context.Context, from FromEmail, to string, email Template) error {
	log.Ctx(ctx).Info().Msgf("Sending email from '%s' to '%s', with subject: '%s', and text:\n%s", from, to, email.Subject, email.Text)

	return nil
}

func NewStdoutEmailer() Emailer {
	return &stdoutEmailer{}
}
