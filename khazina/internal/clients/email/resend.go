package email

import (
	"context"

	"github.com/resend/resend-go/v3"
	"github.com/rs/zerolog/log"
)

type resendEmailer struct {
	resend *resend.Client
}

func (e *resendEmailer) Send(ctx context.Context, from FromEmail, to string, email Template) error {
	resp, err := e.resend.Emails.Send(&resend.SendEmailRequest{
		From:    string(from),
		To:      []string{to},
		Subject: email.Subject,
		Html:    email.HTML,
		Text:    email.Text,
	})
	if err != nil {
		log.Ctx(ctx).Error().Err(err).Msg("failed to send email")
		return err
	}

	log.Ctx(ctx).Info().Str("id", resp.Id).Msg("email sent")

	return nil
}

func NewResendEmailer(resend *resend.Client) Emailer {
	return &resendEmailer{
		resend: resend,
	}
}
