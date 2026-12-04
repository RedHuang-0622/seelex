package port

import (
	"context"

	"github.com/RedHuang-0622/seelex/contract/dto"
)

type AccountActions interface {
	AccountDetailsFor(ctx context.Context, sessionID, name string) (dto.AccountDetails, error)
	AddAccountFor(ctx context.Context, sessionID string, draft dto.AccountDraft) (dto.AccountAddResult, error)
	UpdateAccountFor(ctx context.Context, sessionID string, update dto.AccountUpdate) (dto.AccountDetails, error)
	DeleteAccountFor(ctx context.Context, sessionID, name string) (dto.AccountDetails, error)
	SetAccountWindowFor(ctx context.Context, sessionID, name string, window int) (int, error)
}
