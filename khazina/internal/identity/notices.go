package identity

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/fidraq/fidraq/khazina/internal/clients/email"
	"github.com/fidraq/fidraq/khazina/internal/identity/store"
)

type Notices struct {
	queries   store.Querier
	emailer   email.Emailer
	templates email.Templates
}

type WebhookTurnedOff struct {
	AccountID uuid.UUID
	Live      bool
	URL       string
	Link      string
}

func (n *Notices) WebhookRecipients(ctx context.Context, accountID uuid.UUID) ([]string, error) {
	to, err := n.queries.ListAccountMemberEmails(ctx, store.ListAccountMemberEmailsParams{AccountID: accountID, Roles: RolesWith(ManageWebhooks)})
	if err != nil {
		return nil, fmt.Errorf("list the account's owners and admins: %w", err)
	}
	return to, nil
}

func (n *Notices) WebhookTurnedOff(ctx context.Context, w WebhookTurnedOff, to string) error {
	name, err := n.queries.GetAccountName(ctx, w.AccountID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read the account name: %w", err)
	}
	message, err := n.templates.WebhookTurnedOff(email.WebhookTurnedOff{AccountName: name, Live: w.Live, URL: w.URL, Link: w.Link})
	if err != nil {
		return err
	}
	if err := n.emailer.Send(ctx, email.FromEmail_NoReplyEmail, to, *message); err != nil {
		return fmt.Errorf("send the webhook notice: %w", err)
	}
	return nil
}
