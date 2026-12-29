package auth

import (
	"context"
	"errors"
)

// How far a person is with the first look around.
const (
	// TourNew: the tour opens when they sign in.
	TourNew = "new"
	// TourGuide: the tour is over, and the home page lists what is left to set up.
	TourGuide = "guide"
	// TourDone: neither is shown.
	TourDone = "done"
)

// ErrTour says that a request named a step of the tour that doesn't exist.
var ErrTour = errors.New("The tour can be new, guide or done.")

// Tour returns how far a person is with the first look around.
func (s *Service) Tour(ctx context.Context, user User) (string, error) {
	var state string
	err := s.db.QueryRowContext(ctx, "SELECT tour FROM users WHERE id = ?", user.ID).Scan(&state)
	return state, err
}

// SetTour remembers how far a person is with the first look around, so that
// it doesn't start again in another browser. It is theirs alone: it changes
// nothing that anyone else sees.
func (s *Service) SetTour(ctx context.Context, user User, state string) error {
	if state != TourNew && state != TourGuide && state != TourDone {
		return ErrTour
	}
	_, err := s.db.ExecContext(ctx, "UPDATE users SET tour = ? WHERE id = ?", state, user.ID)
	return err
}
