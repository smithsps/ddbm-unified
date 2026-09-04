package domain

import "errors"

var (
	ErrNotFound          = errors.New("not found")
	ErrConflict          = errors.New("conflicting operation")
	ErrInsufficientFunds = errors.New("insufficient funds")
)
