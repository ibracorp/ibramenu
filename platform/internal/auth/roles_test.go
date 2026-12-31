package auth

import (
	"errors"
	"testing"
)

func TestRoleAllows(t *testing.T) {
	for _, tt := range []struct {
		have, need Role
		want       bool
	}{
		{Admin, Admin, true}, {Admin, Operator, true}, {Admin, Viewer, true},
		{Operator, Admin, false}, {Operator, Operator, true}, {Operator, Viewer, true},
		{Viewer, Admin, false}, {Viewer, Operator, false}, {Viewer, Viewer, true},
		// A role that doesn't exist is never enough, and nothing needs it.
		{"", Viewer, false}, {"owner", Viewer, false}, {Admin, "", false}, {Admin, "owner", false},
	} {
		if got := tt.have.Allows(tt.need); got != tt.want {
			t.Errorf("%q allows %q = %v, want %v", tt.have, tt.need, got, tt.want)
		}
	}
}

func TestPeople(t *testing.T) {
	s, _ := newService(t)
	token := setUp(t, s)
	ada, ok, err := s.Session(t.Context(), token, false)
	if err != nil || !ok || ada.Role != Admin {
		t.Fatalf("the first account is %+v, %v, %v; want an administrator", ada, ok, err)
	}

	for _, tt := range []struct {
		name, password string
		role           Role
		want           error
	}{
		{"", goodPassword, Viewer, ErrName},
		{"Bob", "short", Viewer, ErrPassword},
		{"Bob", goodPassword, "owner", ErrRole},
		{"Bob", goodPassword, "", ErrRole},
		{" ada ", goodPassword, Viewer, ErrNameTaken},
	} {
		if _, err := s.AddPerson(t.Context(), tt.name, tt.role, tt.password); !errors.Is(err, tt.want) {
			t.Errorf("add %q as %q: %v, want %v", tt.name, tt.role, err, tt.want)
		}
	}
	bob, err := s.AddPerson(t.Context(), " Bob ", Viewer, goodPassword)
	if err != nil || bob.Name != "Bob" || bob.Role != Viewer {
		t.Fatalf("add Bob: %+v, %v", bob, err)
	}
	user, bobToken, err := s.SignIn(t.Context(), "192.0.2.1:1", "bob", goodPassword, "")
	if err != nil || user.Role != Viewer {
		t.Fatalf("Bob signs in as %+v, %v", user, err)
	}

	// A new role counts for a session that is already open.
	if _, err := s.SetRole(t.Context(), ada, bob.ID, Operator); err != nil {
		t.Fatal(err)
	}
	if user, _, _ := s.Session(t.Context(), bobToken, false); user.Role != Operator {
		t.Errorf("Bob's open session is %q, want operator", user.Role)
	}
	if _, err := s.SetRole(t.Context(), ada, ada.ID, Viewer); !errors.Is(err, ErrOwnRole) {
		t.Errorf("changing one's own role: %v", err)
	}
	if _, err := s.SetRole(t.Context(), ada, bob.ID, "root"); !errors.Is(err, ErrRole) {
		t.Errorf("a role that doesn't exist: %v", err)
	}
	if _, err := s.SetRole(t.Context(), ada, 99, Viewer); !errors.Is(err, ErrNoUser) {
		t.Errorf("an account that doesn't exist: %v", err)
	}
	// Even past the check for one's own account, the last administrator stays.
	if _, err := s.SetRole(t.Context(), User{ID: bob.ID}, ada.ID, Viewer); !errors.Is(err, ErrLastAdmin) {
		t.Errorf("demoting the last administrator: %v", err)
	}
	if _, err := s.RemovePerson(t.Context(), User{ID: bob.ID}, ada.ID); !errors.Is(err, ErrLastAdmin) {
		t.Errorf("removing the last administrator: %v", err)
	}
	if user, ok, _ := s.Session(t.Context(), token, false); !ok || user.Role != Admin {
		t.Errorf("after the refused changes Ada is %+v, %v", user, ok)
	}

	// A reset signs the person out and turns their two-factor codes off.
	if _, err := s.ResetPerson(t.Context(), ada, ada.ID, "another good password"); !errors.Is(err, ErrOwnReset) {
		t.Errorf("resetting one's own password: %v", err)
	}
	if _, err := s.ResetPerson(t.Context(), ada, bob.ID, "short"); !errors.Is(err, ErrPassword) {
		t.Errorf("a short password: %v", err)
	}
	if name, err := s.ResetPerson(t.Context(), ada, bob.ID, "another good password"); err != nil || name != "Bob" {
		t.Fatalf("reset Bob: %q, %v", name, err)
	}
	if _, ok, _ := s.Session(t.Context(), bobToken, false); ok {
		t.Error("Bob's session survived the reset")
	}
	if _, _, err := s.SignIn(t.Context(), "192.0.2.1:1", "Bob", goodPassword, ""); !errors.Is(err, ErrWrongPassword) {
		t.Errorf("Bob's old password: %v", err)
	}
	_, bobToken, err = s.SignIn(t.Context(), "192.0.2.1:1", "Bob", "another good password", "")
	if err != nil {
		t.Fatal(err)
	}

	people, err := s.People(t.Context())
	if err != nil || len(people) != 2 || people[0].Name != "Ada" || people[0].Role != Admin || people[1].Role != Operator {
		t.Errorf("people = %+v, %v", people, err)
	}

	if _, err := s.RemovePerson(t.Context(), ada, ada.ID); !errors.Is(err, ErrOwnRemove) {
		t.Errorf("removing one's own account: %v", err)
	}
	if name, err := s.RemovePerson(t.Context(), ada, bob.ID); err != nil || name != "Bob" {
		t.Fatalf("remove Bob: %q, %v", name, err)
	}
	if _, ok, _ := s.Session(t.Context(), bobToken, false); ok {
		t.Error("Bob's session survived his account")
	}
	if _, err := s.RemovePerson(t.Context(), ada, bob.ID); !errors.Is(err, ErrNoUser) {
		t.Errorf("removing Bob twice: %v", err)
	}
}

func TestResetPasswordByName(t *testing.T) {
	s, db := newService(t)
	setUp(t, s)
	// The first account is no longer an administrator: the command picks the
	// first one who is.
	if _, err := s.AddPerson(t.Context(), "Bob", Admin, goodPassword); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddPerson(t.Context(), "Cy", Viewer, goodPassword); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE users SET role = 'viewer' WHERE name = 'Ada'"); err != nil {
		t.Fatal(err)
	}
	if name, _, _, err := ResetPassword(t.Context(), db, ""); err != nil || name != "Bob" {
		t.Errorf("without a name: %q, %v; want Bob", name, err)
	}
	name, password, _, err := ResetPassword(t.Context(), db, "cy")
	if err != nil || name != "Cy" {
		t.Fatalf("by name: %q, %v", name, err)
	}
	if user, _, err := s.SignIn(t.Context(), "192.0.2.1:1", "Cy", password, ""); err != nil || user.Role != Viewer {
		t.Errorf("Cy signs in with the new password as %+v, %v", user, err)
	}
	if _, _, _, err := ResetPassword(t.Context(), db, "nobody"); err == nil {
		t.Error("a name that doesn't exist was reset")
	}
}

// Someone with an account of their own must not be able to guess another
// account's password without waiting, by giving their own right password
// after every few guesses.
func TestOwnPasswordDoesNotClearGuessesAtAnother(t *testing.T) {
	s, _ := newService(t)
	token := setUp(t, s)
	ada, _, err := s.Session(t.Context(), token, false)
	if err != nil {
		t.Fatal(err)
	}
	bob, err := s.AddPerson(t.Context(), "Bob", Viewer, goodPassword+" of Bob")
	if err != nil {
		t.Fatal(err)
	}
	const address = "192.0.2.7:1"
	var wait TooManyAttempts
	for guess := 1; guess <= 3*freeAttempts; guess++ {
		_, _, err := s.SignIn(t.Context(), address, ada.Name, "a wrong password", "")
		if errors.As(err, &wait) {
			// Bob's own password still works from here once the wait of the
			// address is over, but it never gave Ada's guesses back.
			return
		}
		if !errors.Is(err, ErrWrongPassword) {
			t.Fatalf("guess %d: %v", guess, err)
		}
		// Bob clears the count of the address with his own password, at
		// sign-in and when a page asks for it again.
		if guess%2 == 0 {
			if _, _, err := s.SignIn(t.Context(), address, "bob", goodPassword+" of Bob", ""); err != nil {
				t.Fatalf("Bob signs in after guess %d: %v", guess, err)
			}
		} else if err := s.Confirm(t.Context(), address, User{ID: bob.ID, Name: bob.Name, Role: Viewer}, goodPassword+" of Bob"); err != nil {
			t.Fatalf("Bob confirms after guess %d: %v", guess, err)
		}
	}
	t.Fatalf("%d wrong guesses at Ada's password from one address never had to wait", 3*freeAttempts)
}
