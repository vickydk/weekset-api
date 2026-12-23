package user

import "errors"

var (
	// ErrUnauthorized is a missing, expired, or false sign-in token, or one
	// whose person has no Weekset account.
	ErrUnauthorized = errors.New("unauthorized")
	// ErrNoAccount is a person who signed in and never chose a role here.
	ErrNoAccount = errors.New("no account yet")
	// ErrAlreadyRegistered is a second signup of the same person.
	ErrAlreadyRegistered = errors.New("already registered")
	// ErrNoEmail is a sign-in that shares no email address.
	ErrNoEmail = errors.New("an email address is needed")
	// ErrSignInUnavailable means the token could not be checked. It says
	// nothing about the person, so nobody is signed out because of it.
	ErrSignInUnavailable = errors.New("sign-in cannot be checked right now")
	// ErrEmailInUse is a second account with the same email.
	ErrEmailInUse = errors.New("email already in use")
	// ErrNotFound is a missing account.
	ErrNotFound = errors.New("not found")
)

// ValidAccountType reports whether signup may create this label.
// A fitness center uses its own route.
func ValidAccountType(value AccountType) bool {
	switch value {
	case AccountClient, AccountTrainer, AccountManager:
		return true
	default:
		return false
	}
}
