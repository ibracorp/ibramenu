package proxmox

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
)

// What IBRAMENU may do on a Proxmox server has three levels. Each level has
// its own user and token in Proxmox, so that looking never uses a token that
// can change or delete anything.
const (
	LevelLook    = "look"
	LevelControl = "control"
	LevelCreate  = "create"
)

// The accounts that the setup command makes. They are the names that the
// guide has always suggested, so accounts made by hand are reused.
const (
	lookUser    = "ibramenu@pve"
	controlUser = "ibramenu-actions@pve"
	createUser  = "ibramenu-create@pve"
	controlRole = "IbramenuPower"
	createRole  = "IbramenuCreate"
	// setupToken is the name of the tokens that the command makes. A token
	// that a person made by hand has another name, and is left alone.
	setupToken = "setup"
	codePrefix = "ibramenu-pve-"
)

// createRoleRights is the role for creating: the rights that change things,
// and the two that let the token see what it made and where there is room.
var createRoleRights = append(slices.Clone(createRights), "VM.Audit", "Datastore.Audit")

var (
	ErrSetupLevels  = errors.New("Choose at least one thing that IBRAMENU may do.")
	ErrSetupGuests  = errors.New("List the guests by their numbers, such as 101, 105.")
	ErrSetupStorage = errors.New("List the storages by their names in Proxmox, such as local, backups.")
	ErrSetupCode    = errors.New("That isn't a setup code. Copy the whole line that starts with ibramenu-pve- from the Proxmox shell.")
	ErrCodeNoLook   = errors.New("This setup code has no read-only token, which a new connection needs. Generate the command again on this page.")
	ErrCodeEmpty    = errors.New("This setup code has no tokens in it. Run the command again and copy the new code.")
)

// SetupChoice is what a person picks before running the setup command.
type SetupChoice struct {
	Look, Control, Create bool
	// Templates adds the privilege to download container templates to the
	// role for creating. It means nothing without Create.
	Templates bool
	// Guests limits control to these guests. Empty means every guest.
	Guests []int
	// Storages limits control and creating to these storages. Empty means
	// every storage.
	Storages []string
}

// SetupCommand returns the command to paste into the shell of a Proxmox
// node, as root. It is plain shell with every step in view, and it is a
// single command: nothing runs before the last line is pasted.
func SetupCommand(choice SetupChoice) (string, error) {
	if !choice.Look && !choice.Control && !choice.Create {
		return "", ErrSetupLevels
	}
	guests := slices.Clone(choice.Guests)
	slices.Sort(guests)
	guests = slices.Compact(guests)
	for _, id := range guests {
		if id < 100 || id > 999999999 {
			return "", ErrSetupGuests
		}
	}
	storages := slices.Clone(choice.Storages)
	slices.Sort(storages)
	storages = slices.Compact(storages)
	for _, name := range storages {
		// The names go into a shell script, so only harmless characters.
		if !storagePattern.MatchString(name) {
			return "", ErrSetupStorage
		}
	}
	if len(guests) > 50 || len(storages) > 50 {
		return "", ErrSetupGuests
	}

	guestPaths, storagePaths := []string{"/vms"}, []string{"/storage"}
	if len(guests) > 0 {
		guestPaths = nil
		for _, id := range guests {
			guestPaths = append(guestPaths, "/vms/"+strconv.Itoa(id))
		}
	}
	if len(storages) > 0 {
		storagePaths = nil
		for _, name := range storages {
			storagePaths = append(storagePaths, "/storage/"+name)
		}
	}
	controlPaths := strings.Join(append(slices.Clone(guestPaths), storagePaths...), " ")
	// A new guest gets a new number, so creating cannot be tied to guests.
	createPaths := strings.Join(append(append([]string{"/vms"}, storagePaths...), "/sdn/zones"), " ")

	var b strings.Builder
	line := func(format string, values ...any) { fmt.Fprintf(&b, format+"\n", values...) }
	line("bash <<'IBRAMENU_SETUP'")
	line("# IBRAMENU setup for a Proxmox VE server. Run it as root, in the shell of a node.")
	line("#")
	line("# What it does:")
	if choice.Look {
		line("#  - Look: the user %s gets Proxmox's own read-only role PVEAuditor on /.", lookUser)
	}
	if choice.Control {
		line("#  - Control guests: the user %s gets the role %s on:", controlUser, controlRole)
		line("#      %s", controlPaths)
		line("#    The role can start and stop guests, work with their snapshots and back them up.")
	}
	if choice.Create {
		line("#  - Create guests: the user %s gets the role %s on:", createUser, createRole)
		line("#      %s", createPaths)
		line("#    Proxmox has one privilege for creating and deleting, so this role can also delete.")
		if choice.Templates {
			line("#    It can also download container templates, with the privilege %s,", templateRight)
			line("#    which lets it add and remove templates and ISO images on that storage.")
		}
	}
	line("#  - Each of these users gets one API token named %q. Users and roles that already", setupToken)
	line("#    exist are reused, and tokens that you created yourself are kept. A %q token from an", setupToken)
	line("#    earlier run is replaced, so the code from that run stops working.")
	line("#  - It reads the fingerprint of this node's certificate and prints a setup code.")
	line("# It changes nothing else, and sends nothing over the network.")
	line("set -eu")
	line(`[ "$(id -u)" = 0 ] || { echo "Run this as root."; exit 1; }`)
	line(`command -v pveum >/dev/null || { echo "pveum is missing, so this is not a Proxmox VE server."; exit 1; }`)
	line("")
	line(`# account LEVEL USER ROLE "RIGHTS" PATH...`)
	line("# Makes the user and the role unless they exist, gives the user the role on each path,")
	line("# and makes it a new token.")
	line(`code="v=1"`)
	line("account() {")
	line("  level=$1 user=$2 role=$3 rights=$4")
	line("  shift 4")
	line(`  pveum user add "$user" --comment IBRAMENU 2>/dev/null || pveum user modify "$user" --comment IBRAMENU`)
	line(`  if [ -n "$rights" ]; then`)
	line(`    pveum role add "$role" --privs "$rights" 2>/dev/null || pveum role modify "$role" --privs "$rights"`)
	line("  fi")
	line(`  for path in "$@"; do`)
	line(`    pveum acl modify "$path" --users "$user" --roles "$role"`)
	line("  done")
	line(`  pveum user token remove "$user" %s >/dev/null 2>&1 || true`, setupToken)
	line(`  secret=$(pveum user token add "$user" %s --privsep 0 --comment IBRAMENU --output-format json |`, setupToken)
	line(`    grep -oE '[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}' | head -n 1)`)
	line(`  [ -n "$secret" ] || { echo "Proxmox did not give a token to $user. Nothing was sent anywhere."; exit 1; }`)
	line(`  code="$code`)
	line(`$level $user!%s $secret"`, setupToken)
	line(`  echo "Ready: $level ($user)"`)
	line("}")
	line("")
	if choice.Look {
		line(`account %s %s PVEAuditor "" /`, LevelLook, lookUser)
	}
	if choice.Control {
		line(`account %s %s %s "%s" %s`, LevelControl, controlUser, controlRole, strings.Join(actionRights, " "), controlPaths)
		// A wider grant from an earlier setup would defeat the limit.
		if len(guests) > 0 {
			line(`pveum acl delete /vms --users %s --roles %s 2>/dev/null || true`, controlUser, controlRole)
		}
		if len(storages) > 0 {
			line(`pveum acl delete /storage --users %s --roles %s 2>/dev/null || true`, controlUser, controlRole)
		}
	}
	if choice.Create {
		rights := slices.Clone(createRoleRights)
		if choice.Templates {
			rights = append(rights, templateRight)
		}
		line(`account %s %s %s "%s" %s`, LevelCreate, createUser, createRole, strings.Join(rights, " "), createPaths)
		if len(storages) > 0 {
			line(`pveum acl delete /storage --users %s --roles %s 2>/dev/null || true`, createUser, createRole)
		}
	}
	line("")
	line("# The certificate that this node shows to IBRAMENU, so that you need not compare it by eye.")
	line("cert=/etc/pve/local/pveproxy-ssl.pem")
	line(`[ -e "$cert" ] || cert=/etc/pve/local/pve-ssl.pem`)
	line(`fingerprint=$(openssl x509 -in "$cert" -noout -fingerprint -sha256 2>/dev/null | cut -d= -f2 || true)`)
	line(`[ -z "$fingerprint" ] || code="$code`)
	line(`fingerprint $fingerprint"`)
	line("")
	line("echo")
	line(`echo "Done. Paste this setup code into IBRAMENU. It holds the new tokens, so treat it like a password:"`)
	line("echo")
	line(`echo "%s$(printf '%%s\n' "$code" | base64 -w 0)"`, codePrefix)
	line("echo")
	line("IBRAMENU_SETUP")
	return b.String(), nil
}

// A Token is the ID and the secret of an API token.
type Token struct{ ID, Secret string }

// SetupCode is what the setup command printed: a token for each level that
// was chosen, and the certificate of the node it ran on.
type SetupCode struct {
	Look, Control, Create Token
	Fingerprint           string
}

// ParseSetupCode reads a setup code. Line breaks and spaces in it are
// ignored, because a terminal wraps a long line.
func ParseSetupCode(text string) (SetupCode, error) {
	text = strings.Join(strings.Fields(text), "")
	if len(text) > 4000 || !strings.HasPrefix(text, codePrefix) {
		return SetupCode{}, ErrSetupCode
	}
	raw, err := base64.RawStdEncoding.DecodeString(strings.TrimRight(strings.TrimPrefix(text, codePrefix), "="))
	if err != nil {
		return SetupCode{}, ErrSetupCode
	}
	var code SetupCode
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if lines[0] != "v=1" {
		return SetupCode{}, ErrSetupCode
	}
	for _, line := range lines[1:] {
		words := strings.Fields(line)
		if len(words) == 0 {
			continue
		}
		if words[0] == "fingerprint" && len(words) == 2 {
			// A certificate in a form this version does not know is left out:
			// the person is then asked to confirm it, as without a code.
			if fingerprint := strings.ToUpper(words[1]); fingerprintPattern.MatchString(fingerprint) {
				code.Fingerprint = fingerprint
			}
			continue
		}
		token := map[string]*Token{LevelLook: &code.Look, LevelControl: &code.Control, LevelCreate: &code.Create}[words[0]]
		if token == nil {
			continue // a level from a newer version
		}
		if len(words) != 3 || len(words[1]) > 200 || !tokenIDPattern.MatchString(words[1]) || !validSecret(words[2]) {
			return SetupCode{}, ErrSetupCode
		}
		*token = Token{ID: words[1], Secret: words[2]}
	}
	if code.Look.ID == "" && code.Control.ID == "" && code.Create.ID == "" {
		return SetupCode{}, ErrCodeEmpty
	}
	return code, nil
}

// LevelResult says how one level of a setup code went.
type LevelResult struct {
	Level string `json:"level"`
	// TokenID is the token that is now in use for the level.
	TokenID string `json:"tokenId,omitempty"`
	// Problem says why the token of the level was not saved.
	Problem string `json:"problem,omitempty"`
}

// UseSetupCode saves the tokens of a setup code for a connected server. Each
// token is checked like one that is entered by hand. One that fails leaves
// what was saved before as it is, and the others are still saved.
//
// look says whether the token for looking is taken too. A new connection has
// just saved it.
func (s *Service) UseSetupCode(ctx context.Context, id int64, code SetupCode, look bool) (Connection, []LevelResult, error) {
	connection, err := s.connection(ctx, id)
	if err != nil {
		return Connection{}, nil, err
	}
	var results []LevelResult
	try := func(level string, token Token, save func() (Connection, error)) {
		if token.ID == "" {
			return
		}
		result := LevelResult{Level: level}
		switch saved, err := save(); {
		case err == nil:
			connection, result.TokenID = saved, token.ID
		case errors.As(err, new(MoreThanNeeded)):
			var more MoreThanNeeded
			errors.As(err, &more)
			result.Problem = more.Error() + " It also has these privileges: " + strings.Join(more.Rights, ", ") + "."
		case errors.As(err, new(CanChange)):
			var more CanChange
			errors.As(err, &more)
			result.Problem = more.Error() + " It also has these privileges: " + strings.Join(more.Rights, ", ") + "."
		case ForPerson(err):
			result.Problem = err.Error()
		default:
			result.Problem = "Something went wrong. The server's log has the details."
			slog.Error("a token from a setup code could not be saved", "address", connection.Address, "level", level, "error", err)
		}
		results = append(results, result)
	}
	if look {
		try(LevelLook, code.Look, func() (Connection, error) { return s.setReadToken(ctx, id, code.Look) })
	}
	try(LevelControl, code.Control, func() (Connection, error) {
		return s.SetActionToken(ctx, id, code.Control.ID, code.Control.Secret, false)
	})
	try(LevelCreate, code.Create, func() (Connection, error) {
		return s.SetCreateToken(ctx, id, code.Create.ID, code.Create.Secret, false)
	})
	if len(results) == 0 {
		return Connection{}, nil, ErrCodeEmpty
	}
	return connection, results, nil
}

// setReadToken replaces the token that IBRAMENU reads a connected server with.
func (s *Service) setReadToken(ctx context.Context, id int64, token Token) (Connection, error) {
	c, err := s.connection(ctx, id)
	if err != nil {
		return Connection{}, err
	}
	// The same server and the same certificate as the connection.
	client := NewClient(c.Address, token.ID, token.Secret, c.Fingerprint)
	defer client.Close()
	if c.Version, err = client.Version(ctx); err != nil {
		return Connection{}, saved(err)
	}
	reading, changing, err := client.Rights(ctx)
	if err != nil {
		return Connection{}, saved(err)
	}
	if len(reading)+len(changing) == 0 {
		return Connection{}, ErrNoRights
	}
	if len(changing) > 0 {
		return Connection{}, CanChange{changing}
	}
	result, err := s.db.ExecContext(ctx, "UPDATE proxmox_connections SET token_id = ?, secret = ? WHERE id = ?",
		token.ID, s.box.Seal(token.Secret, purpose(c.Address)), id)
	if err != nil {
		return Connection{}, err
	}
	if changed, err := result.RowsAffected(); err != nil {
		return Connection{}, err
	} else if changed == 0 {
		return Connection{}, ErrNotFound
	}
	c.TokenID = token.ID
	return c, nil
}
