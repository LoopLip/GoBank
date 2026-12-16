package domain

import "errors"

const (
	RoleUser  = "user"
	RoleAdmin = "admin"
)

type User struct {
	ID    string `json:"id"`
	Email string `json:"email"`
	Role  string `json:"role"`
}

var (
	ErrInvalidInput = errors.New("invalid email or password format")
	ErrCredentials  = errors.New("invalid credentials")
	ErrEmailTaken   = errors.New("email already registered")
	ErrUserMissing  = errors.New("user not found")
)
