package domain

import (
	"errors"
	"fmt"
)

var (
	ErrMarketClosed      = fmt.Errorf("market closed: %w", ErrConflict)
	ErrSideTaken         = fmt.Errorf("side taken: %w", ErrConflict)
	ErrNotFound          = errors.New("not found")
	ErrConflict          = errors.New("conflicting operation")
	ErrInsufficientFunds = errors.New("insufficient funds")
)
