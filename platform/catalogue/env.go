package catalogue

import (
	"crypto/rand"
	"fmt"
	"regexp"
	"strings"
)

// Setting is one line of an app's .env file.
type Setting struct {
	Name, Value string
	Secret      bool
}

// Settings works out every value compose.yaml needs: IBRAMENU's own values,
// the inputs, the storage folders and the secrets. given holds the values
// someone chose; for everything else the recipe's default is used, and a
// secret is created. A secret in given is kept, which is how an app keeps its
// passwords through upgrades.
//
// An input without a default must be in given. TestValues makes them up for
// trying a recipe out.
func (r *Recipe) Settings(given map[string]string) ([]Setting, error) {
	values := map[string]string{}
	var out []Setting
	set := func(name, value string, secret bool) {
		values[name] = value
		out = append(out, Setting{Name: name, Value: value, Secret: secret})
	}
	for _, name := range []string{"TZ", "PUID", "PGID", "HOST_ADDRESS", "SHARED_NETWORK"} {
		value := BuiltIns[name]
		if v, ok := given[name]; ok {
			value = v
		}
		set(name, value, false)
	}
	for _, in := range r.Inputs {
		value, ok := given[in.Name]
		if !ok {
			if in.Default == nil {
				return nil, fmt.Errorf("%s (%s) needs a value", in.Name, in.Label)
			}
			value = reference.ReplaceAllStringFunc(*in.Default, func(ref string) string {
				return values[ref[2:len(ref)-1]]
			})
		}
		if message := checkValue(in, value); message != "" {
			return nil, fmt.Errorf("%s %s", in.Name, message)
		}
		set(in.Name, value, in.Type == "password")
	}
	for _, s := range r.Storage {
		if s.Folder == "" {
			continue
		}
		value := s.Folder
		if v, ok := given[s.Name]; ok {
			value = v
		}
		set(s.Name, value, false)
	}
	for _, s := range r.Secrets {
		value, ok := given[s.Name]
		if !ok {
			var err error
			if value, err = newSecret(s); err != nil {
				return nil, err
			}
		}
		set(s.Name, value, true)
	}
	return out, nil
}

// TestValues returns made-up values for the inputs that have no default, so
// that a recipe can be started in a test. They are not for real installs.
func (r *Recipe) TestValues() map[string]string {
	values := map[string]string{}
	for _, in := range r.Inputs {
		if in.Default != nil {
			continue
		}
		switch in.Type {
		case "port":
			values[in.Name] = "18080"
		case "path":
			values[in.Name] = "/tmp/ibramenu-test"
		case "url":
			values[in.Name] = "http://127.0.0.1"
		case "number":
			values[in.Name] = "1"
		case "boolean":
			values[in.Name] = "false"
		case "choice":
			if len(in.Choices) > 0 {
				values[in.Name] = in.Choices[0]
			}
		default:
			values[in.Name] = "ibramenu-test"
		}
	}
	return values
}

var plainValue = regexp.MustCompile(`^[A-Za-z0-9_./:@%+,=-]*$`)

// EnvFile writes settings as the .env file that Docker Compose reads.
func EnvFile(settings []Setting) (string, error) {
	var b strings.Builder
	for _, s := range settings {
		switch {
		case plainValue.MatchString(s.Value):
			fmt.Fprintf(&b, "%s=%s\n", s.Name, s.Value)
		case strings.ContainsAny(s.Value, "'\n\r"):
			return "", fmt.Errorf("%s cannot contain a line break or a single quote", s.Name)
		default:
			fmt.Fprintf(&b, "%s='%s'\n", s.Name, s.Value)
		}
	}
	return b.String(), nil
}

func newSecret(s Secret) (string, error) {
	alphabet := "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	if s.Characters == "hex" {
		alphabet = "0123456789abcdef"
	}
	out := make([]byte, 0, s.Length)
	buffer := make([]byte, 1)
	// Throw away bytes that would make some characters more likely than others.
	limit := byte(256 - 256%len(alphabet))
	for len(out) < s.Length {
		if _, err := rand.Read(buffer); err != nil {
			return "", err
		}
		if limit == 0 || buffer[0] < limit {
			out = append(out, alphabet[int(buffer[0])%len(alphabet)])
		}
	}
	return string(out), nil
}
