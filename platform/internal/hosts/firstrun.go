package hosts

// What an app is like the first time it starts: who can use it before
// anyone has set it up, and what to do straight after installing it. Each
// recipe says it under "first_run" in its app.yaml.

// What someone who reaches a new app finds, before its owner has set it up.
const (
	// StartOpen is an app without a sign-in: whoever reaches it can use it.
	StartOpen = "open"
	// StartSetup is an app whose first visitor creates the administrator
	// account, or runs the first-time setup.
	StartSetup = "setup"
	// StartPassword is an app that starts with a password everyone can look up.
	StartPassword = "password"
	// StartSignUp is an app where every visitor can create an account.
	StartSignUp = "signup"
	// StartOwn is an app that has its own sign-in from the first start, or
	// that is made to face the internet. Nothing is said about it. A recipe
	// writes it as "own".
	StartOwn = ""
)

// firstRun returns what to know straight after installing an app: the
// recipe's own first steps, or without them what its way of starting means.
func firstRun(name, start, notes string) string {
	if notes != "" {
		return notes
	}
	switch start {
	case StartOpen:
		return name + " has no sign-in, so anyone who can reach it can use it."
	case StartSetup:
		return "The first person to open " + name + " sets it up and becomes its administrator, so open it straight after installing."
	case StartPassword:
		return name + " starts with a password that anyone can look up. Sign in and change it straight after installing."
	case StartSignUp:
		return "Anyone who can reach " + name + " can create an account until you turn sign-ups off."
	}
	return ""
}
