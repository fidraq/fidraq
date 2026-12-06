package identity

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/fidraq/fidraq/khazina/internal/identity/store"
)

type (
	ListOrganizationsForUserRequest struct {
		UserID uuid.UUID
	}
	ListOrganizationsForUserResponse struct {
		Organizations []Organization
	}
)

type Organization struct {
	ID       uuid.UUID
	Name     string
	Role     store.OrganizationRole
	Accounts []Account
}

type Account struct {
	ID   uuid.UUID
	Name string
}

type Organizations struct {
	queries store.TransactionQuerier
}

func (o *Organizations) ListForUser(ctx context.Context, r ListOrganizationsForUserRequest) (*ListOrganizationsForUserResponse, error) {
	rows, err := o.queries.ListOrganizationsWithAccountsForUser(ctx, r.UserID)
	if err != nil {
		return nil, fmt.Errorf("list organizations: %w", err)
	}

	var organizations []Organization
	index := map[uuid.UUID]int{}
	for _, row := range rows {
		i, seen := index[row.OrganizationID]
		if !seen {
			i = len(organizations)
			index[row.OrganizationID] = i
			organizations = append(organizations, Organization{
				ID:       row.OrganizationID,
				Name:     row.OrganizationName,
				Role:     row.Role,
				Accounts: []Account{},
			})
		}
		if row.AccountID != nil && row.AccountName != nil {
			organizations[i].Accounts = append(organizations[i].Accounts, Account{ID: *row.AccountID, Name: *row.AccountName})
		}
	}

	return &ListOrganizationsForUserResponse{Organizations: organizations}, nil
}
