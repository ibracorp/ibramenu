package auth

import (
	"errors"
	"testing"
)

func TestChangePassword(t *testing.T) {
	s, _ := newService(t)
	here := setUp(t, s)
	user, elsewhere, err := s.SignIn(t.Context(), "192.0.2.2:1", "Ada", goodPassword, "")
	if err != nil {
		t.Fatal(err)
	}
	const next = "a much better password"
	for _, tt := range []struct {
		name, current, next string
		want                error
	}{
		{"wrong current password", "not my password", next, ErrNotConfirmed},
		{"short new password", goodPassword, "elevenchars", ErrPassword},
		{"the same password", goodPassword, goodPassword, ErrSamePassword},
	} {
		if err := s.ChangePassword(t.Context(), "192.0.2.1:1", user, here, tt.current, tt.next); !errors.Is(err, tt.want) {
			t.Errorf("%s: error = %v, want %v", tt.name, err, tt.want)
		}
	}
	if _, ok, _ := s.Session(t.Context(), elsewhere, false); !ok {
		t.Fatal("a refused change ended a session")
	}

	if err := s.ChangePassword(t.Context(), "192.0.2.1:1", user, here, goodPassword, next); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.Session(t.Context(), here, false); !ok {
		t.Error("the session that changed the password ended")
	}
	if _, ok, _ := s.Session(t.Context(), elsewhere, false); ok {
		t.Error("another session still works after the change")
	}
	if _, _, err := s.SignIn(t.Context(), "192.0.2.1:1", "Ada", goodPassword, ""); !errors.Is(err, ErrWrongPassword) {
		t.Errorf("the old password gave %v", err)
	}
	if _, _, err := s.SignIn(t.Context(), "192.0.2.1:1", "Ada", next, ""); err != nil {
		t.Errorf("the new password gave %v", err)
	}
}

func TestChangePasswordSlowsGuessing(t *testing.T) {
	s, _ := newService(t)
	token := setUp(t, s)
	user, _, _ := s.Session(t.Context(), token, false)
	var last error
	for range freeAttempts + 1 {
		last = s.ChangePassword(t.Context(), "192.0.2.1:1", user, token, "a wrong guess", "a much better password")
	}
	if !errors.As(last, new(TooManyAttempts)) {
		t.Errorf("after many wrong passwords: got %v, want a wait", last)
	}
}
