package proxmox

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/crypto/ssh"
)

// CreateProblem is why a guest cannot be created, in words for the person.
type CreateProblem string

func (e CreateProblem) Error() string { return string(e) }

const (
	ErrCreateOff    = CreateProblem("Creating is turned off for this server. Add a create token first.")
	ErrNoCreate     = CreateProblem("The token works, but it can't create guests. Give it the VM.Allocate privilege.")
	ErrKind         = CreateProblem("Choose what to create: a container or a virtual machine.")
	ErrNode         = CreateProblem("Choose a node that is online.")
	ErrGuestID      = CreateProblem("The ID must be a number from 100 to 999999999.")
	ErrIDTaken      = CreateProblem("Proxmox already has a guest with this ID. Choose another ID.")
	ErrGuestName    = CreateProblem("The name can be up to 63 lowercase letters, digits and dashes, and must start and end with a letter or digit.")
	ErrNoTemplate   = CreateProblem("This template is no longer on the node. Choose another one.")
	ErrDiskStorage  = CreateProblem("This storage can't hold this guest's disk on this node. Choose another one.")
	ErrBridge       = CreateProblem("This bridge isn't on the node. Choose another one.")
	ErrCores        = CreateProblem("CPU cores must be between 1 and the number the node has.")
	ErrMemory       = CreateProblem("Memory must be between 128 MB and what the node has.")
	ErrDisk         = CreateProblem("Disk size must be between 2 and 4096 GB.")
	ErrDiskSmaller  = CreateProblem("The disk can't be smaller than the template's disk.")
	ErrAddressForm  = CreateProblem("Choose DHCP, or enter a static address in CIDR form, such as 192.0.2.50/24.")
	ErrGateway      = CreateProblem("Enter the gateway address, such as 192.0.2.1. It must be on the same network as the guest's address.")
	ErrDNS          = CreateProblem("Enter a single DNS server address, such as 192.0.2.1, or leave it empty.")
	ErrSSHKey       = CreateProblem("That isn't a public SSH key. It should be a single line starting with ssh-ed25519, ssh-rsa or ecdsa-, from a file such as id_ed25519.pub or id_rsa.pub.")
	ErrKeyNeeded    = CreateProblem("A virtual machine needs your public SSH key, because that's the only way to sign in to it.")
	ErrPassword     = CreateProblem("A console password must be 12 to 64 characters, with no line breaks. Leave it empty if you don't want one.")
	ErrAgentKind    = CreateProblem("The QEMU guest agent is for virtual machines. A container doesn't need one.")
	ErrLoginName    = CreateProblem("The username can be up to 32 lowercase letters, digits, dashes and underscores, must start with a letter, and can't be root.")
	ErrNoCloudInit  = CreateProblem("This template has no Cloud-Init drive, so Proxmox can't give the new machine its name, address and key. Add one to the template in Proxmox, under Hardware.")
	ErrNotOurs      = CreateProblem("This guest wasn't created by this run, so IBRAMENU won't touch it.")
	ErrStillCreated = CreateProblem("Proxmox is still working on this guest. Try again in a moment.")
)

// createRights is everything the create token can need. More rights than
// these are only accepted after a warning. VM.Backup is what lets it read a
// backup that it restores as a new guest.
var createRights = []string{"VM.Allocate", "VM.Clone", "VM.Config.CPU", "VM.Config.Memory", "VM.Config.Disk", "VM.Config.Network",
	"VM.Config.Options", "VM.Config.Cloudinit", "VM.PowerMgmt", "VM.Backup", "Datastore.AllocateSpace", "SDN.Use"}

// CreateRights lists the rights that IBRAMENU uses to create guests.
func CreateRights() []string { return slices.Clone(createRights) }

// SetCreateToken saves the token that may create guests on a connected
// server. It returns MoreThanNeeded when the person has to confirm first.
func (s *Service) SetCreateToken(ctx context.Context, id int64, tokenID, secret string, allowMore bool) (Connection, error) {
	tokenID, secret = strings.TrimSpace(tokenID), strings.TrimSpace(secret)
	if len(tokenID) > 200 || !tokenIDPattern.MatchString(tokenID) {
		return Connection{}, ErrTokenID
	}
	if !validSecret(secret) {
		return Connection{}, ErrSecret
	}
	c, err := s.connection(ctx, id)
	if err != nil {
		return Connection{}, err
	}
	// The same server and the same certificate as the connection.
	client := NewClient(c.Address, tokenID, secret, c.Fingerprint)
	defer client.Close()
	if c.Version, err = client.Version(ctx); err != nil {
		return Connection{}, saved(err)
	}
	_, changing, err := client.Rights(ctx)
	if err != nil {
		return Connection{}, saved(err)
	}
	if !slices.Contains(changing, "VM.Allocate") {
		return Connection{}, ErrNoCreate
	}
	var more []string
	for _, right := range changing {
		if !slices.Contains(createRights, right) && right != templateRight {
			more = append(more, right)
		}
	}
	if len(more) > 0 && !allowMore {
		return Connection{}, MoreThanNeeded{more}
	}
	result, err := s.db.ExecContext(ctx, "UPDATE proxmox_connections SET create_token_id = ?, create_secret = ? WHERE id = ?",
		tokenID, s.box.Seal(secret, createPurpose(c.Address)), id)
	if err != nil {
		return Connection{}, err
	}
	if changed, err := result.RowsAffected(); err != nil {
		return Connection{}, err
	} else if changed == 0 {
		return Connection{}, ErrNotFound
	}
	c.CreateTokenID = tokenID
	return c, nil
}

// RemoveCreateToken forgets the create token. It returns the address of the server.
func (s *Service) RemoveCreateToken(ctx context.Context, id int64) (string, error) {
	var address string
	err := s.db.QueryRowContext(ctx,
		"UPDATE proxmox_connections SET create_token_id = '', create_secret = NULL WHERE id = ? RETURNING address", id).Scan(&address)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return address, err
}

func createPurpose(address string) string { return "proxmox-create:" + address }

// createClient returns a client that uses the create token.
func (s *Service) createClient(ctx context.Context, id int64) (*Client, error) {
	var address, tokenID, fingerprint string
	var sealed []byte
	err := s.db.QueryRowContext(ctx, "SELECT address, create_token_id, create_secret, fingerprint FROM proxmox_connections WHERE id = ?", id).
		Scan(&address, &tokenID, &sealed, &fingerprint)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	} else if err != nil {
		return nil, err
	}
	if tokenID == "" {
		return nil, ErrCreateOff
	}
	secret, err := s.box.Open(sealed, createPurpose(address))
	if err != nil {
		return nil, ErrUnsealed
	}
	return NewClient(address, tokenID, secret, fingerprint), nil
}

// Address returns the address of a connected server.
func (s *Service) Address(ctx context.Context, id int64) (string, error) {
	c, err := s.connection(ctx, id)
	return c.Address, err
}

// Spec is the guest that a person asks for.
type Spec struct {
	// Kind is "container" or "vm".
	Kind string `json:"kind"`
	Node string `json:"node"`
	ID   int    `json:"id"`
	// Name is the name of the guest, and its name on the network.
	Name string `json:"name"`
	// Template is what the guest is made from. For a container it is a
	// volume such as local:vztmpl/debian-13-standard_13.1-2_amd64.tar.zst,
	// for a virtual machine the ID of a template with a Cloud-Init drive.
	Template string `json:"template"`
	// Storage holds the disk.
	Storage  string `json:"storage"`
	DiskGB   int    `json:"diskGb"`
	Cores    int    `json:"cores"`
	MemoryMB int    `json:"memoryMb"`
	// Bridge is the network of the node that the guest is attached to.
	Bridge string `json:"bridge"`
	// Address is "dhcp", or an address with its network size. Gateway and
	// DNS go with an address that is entered.
	Address string `json:"address"`
	Gateway string `json:"gateway,omitempty"`
	DNS     string `json:"dns,omitempty"`
	// Login is the name to sign in with on a virtual machine. On a
	// container it is always root.
	Login string `json:"login,omitempty"`
	// SSHKey is the person's public key. A public key is no secret.
	SSHKey string `json:"sshKey,omitempty"`
	// Password is an optional password for the console of the new guest: of
	// the login name on a virtual machine, of root in a container. It is a
	// secret: a run takes it out before it saves the rest.
	Password string `json:"password,omitempty"`
	// HasPassword says that the machine was given a console password.
	HasPassword bool `json:"hasPassword,omitempty"`
	// OnBoot starts the guest when its node starts.
	OnBoot bool `json:"onBoot"`
	// GuestAgent turns the QEMU guest agent of a new virtual machine on or
	// off in Proxmox. Left out, the machine keeps what its template has.
	// Proxmox then expects the program qemu-guest-agent inside the machine.
	GuestAgent *bool `json:"guestAgent,omitempty"`

	// These are filled in by CheckSpec for a virtual machine, from its template.
	Disk     string `json:"disk,omitempty"`     // the disk that is grown, such as scsi0
	NetModel string `json:"netModel,omitempty"` // such as virtio
}

// CreateOptions is what a person can choose from when creating a guest.
type CreateOptions struct {
	// NextID is a free ID that Proxmox suggests.
	NextID int          `json:"nextId"`
	Nodes  []CreateNode `json:"nodes"`
}

// CreateNode is a node that is online, and what it offers.
type CreateNode struct {
	Name        string `json:"name"`
	CPUs        int    `json:"cpus"`
	MaxMemoryMB int    `json:"maxMemoryMb"`
	// Bridges are the networks a guest can be attached to.
	Bridges []string `json:"bridges"`
	// ContainerStorage and VMStorage can hold the disk of a new guest.
	ContainerStorage []StorageChoice `json:"containerStorage"`
	VMStorage        []StorageChoice `json:"vmStorage"`
	// ContainerTemplates are the downloaded templates for containers.
	ContainerTemplates []ContainerTemplate `json:"containerTemplates"`
	// VMTemplates are the templates for virtual machines on this node.
	VMTemplates []VMTemplate `json:"vmTemplates"`
	// Problem says what could not be read about this node.
	Problem string `json:"problem,omitempty"`
}

// StorageChoice is a storage with its free space in bytes.
type StorageChoice struct {
	Name string `json:"name"`
	Free int64  `json:"free"`
}

// ContainerTemplate is a downloaded image that containers are made from.
type ContainerTemplate struct {
	// Volume is how Proxmox names it. Name is the name of its file.
	Volume string `json:"volume"`
	Name   string `json:"name"`
}

// VMTemplate is a virtual machine that was turned into a template.
type VMTemplate struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
	// CloudInit is true if it has a Cloud-Init drive. Without one it cannot be used.
	CloudInit bool `json:"cloudInit"`
	// DiskGB is the size of its disk, which a new machine cannot go below.
	DiskGB   int `json:"diskGb"`
	Cores    int `json:"cores"`
	MemoryMB int `json:"memoryMb"`
	// GuestAgent is true if the QEMU guest agent is turned on for it.
	GuestAgent bool `json:"guestAgent"`
	// Firewall is true if Proxmox's firewall is on for its network card, and
	// VLAN is the tag of that card, or 0. A new machine keeps both.
	Firewall bool `json:"firewall"`
	VLAN     int  `json:"vlan,omitempty"`
	// disk is the name of its first disk, and netModel the kind of its network card.
	disk, netModel string
}

func hasContent(r resource, kind string) bool {
	return slices.Contains(strings.Split(r.Content, ","), kind)
}

var (
	bridgePattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.-]{0,19}$`)
	// A volume of a container template: storage:vztmpl/file.
	volumePattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9._-]{0,98}[A-Za-z0-9]:vztmpl/[A-Za-z0-9][A-Za-z0-9._+-]{0,200}$`)
	namePattern   = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	loginPattern  = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)
	nodePattern   = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?$`)
	diskPattern   = regexp.MustCompile(`^(scsi|virtio|sata|ide)\d{1,2}$`)
	sizePattern   = regexp.MustCompile(`(?:^|,)size=(\d+)([KMGT]?)(?:,|$)`)
)

// CreateOptions reads what a guest can be made from on a server. It only
// reads, with the read-only token.
func (s *Service) CreateOptions(ctx context.Context, id int64) (CreateOptions, error) {
	client, err := s.client(ctx, id)
	if err != nil {
		return CreateOptions{}, err
	}
	defer client.Close()
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	options, err := client.createOptions(ctx)
	return options, saved(err)
}

func (c *Client) createOptions(ctx context.Context) (CreateOptions, error) {
	var resources []resource
	if err := c.get(ctx, "/cluster/resources", &resources); err != nil {
		return CreateOptions{}, err
	}
	options := CreateOptions{Nodes: []CreateNode{}}
	var next number
	if err := c.get(ctx, "/cluster/nextid", &next); err == nil {
		options.NextID = int(next)
	}
	for _, r := range resources {
		if r.Type != "node" || r.Status != "online" || !nodePattern.MatchString(r.Node) {
			continue
		}
		node := CreateNode{Name: r.Node, CPUs: int(r.MaxCPU), MaxMemoryMB: int(int64(r.MaxMem) >> 20), Bridges: []string{},
			ContainerStorage: []StorageChoice{}, VMStorage: []StorageChoice{}, ContainerTemplates: []ContainerTemplate{}, VMTemplates: []VMTemplate{}}
		problem := func(err error) {
			if node.Problem == "" && err != nil {
				node.Problem = "Couldn't read everything about this node. " + forLog(err)
			}
		}
		var networks []struct{ Iface, Type string }
		problem(c.get(ctx, "/nodes/"+url.PathEscape(r.Node)+"/network?type=any_bridge", &networks))
		for _, network := range networks {
			if bridgePattern.MatchString(network.Iface) {
				node.Bridges = append(node.Bridges, network.Iface)
			}
		}
		slices.Sort(node.Bridges)
		for _, storage := range resources {
			if storage.Type != "storage" || storage.Node != r.Node || storage.Status != "available" || !storagePattern.MatchString(storage.Storage) {
				continue
			}
			choice := StorageChoice{storage.Storage, max(0, int64(storage.MaxDisk)-int64(storage.Disk))}
			if hasContent(storage, "rootdir") {
				node.ContainerStorage = append(node.ContainerStorage, choice)
			}
			if hasContent(storage, "images") {
				node.VMStorage = append(node.VMStorage, choice)
			}
			if hasContent(storage, "vztmpl") {
				var list []struct{ VolID string }
				problem(c.get(ctx, "/nodes/"+url.PathEscape(r.Node)+"/storage/"+storage.Storage+"/content?content=vztmpl", &list))
				for _, entry := range list {
					if volumePattern.MatchString(entry.VolID) {
						_, file, _ := strings.Cut(entry.VolID, "/")
						if forOtherProcessor("", file) {
							continue // a container from it could never start on this node
						}
						node.ContainerTemplates = append(node.ContainerTemplates, ContainerTemplate{entry.VolID, file})
					}
				}
			}
		}
		for _, guest := range resources {
			if guest.Type != "qemu" || guest.Node != r.Node || guest.Template == 0 {
				continue
			}
			template, err := c.vmTemplate(ctx, r.Node, int(guest.VMID))
			problem(err)
			if err == nil {
				template.Name = guest.Name
				node.VMTemplates = append(node.VMTemplates, template)
			}
		}
		slices.SortFunc(node.ContainerTemplates, func(a, b ContainerTemplate) int { return strings.Compare(a.Volume, b.Volume) })
		slices.SortFunc(node.ContainerStorage, func(a, b StorageChoice) int { return strings.Compare(a.Name, b.Name) })
		slices.SortFunc(node.VMStorage, func(a, b StorageChoice) int { return strings.Compare(a.Name, b.Name) })
		slices.SortFunc(node.VMTemplates, func(a, b VMTemplate) int { return a.ID - b.ID })
		options.Nodes = append(options.Nodes, node)
	}
	slices.SortFunc(options.Nodes, func(a, b CreateNode) int { return strings.Compare(a.Name, b.Name) })
	return options, nil
}

// config reads the settings of a guest as text.
func (c *Client) config(ctx context.Context, node, kind string, id int) (map[string]string, error) {
	var raw map[string]any
	if err := c.get(ctx, guestAPI(node, kind, id)+"/config", &raw); err != nil {
		return nil, err
	}
	config := make(map[string]string, len(raw))
	for name, value := range raw {
		switch v := value.(type) {
		case string:
			config[name] = v
		case float64:
			config[name] = strconv.FormatFloat(v, 'f', -1, 64)
		}
	}
	return config, nil
}

// guestAPI is the address of a guest in the API. kind is "vm" or "container".
func guestAPI(node, kind string, id int) string {
	api := "/qemu/"
	if kind == "container" {
		api = "/lxc/"
	}
	return "/nodes/" + url.PathEscape(node) + api + strconv.Itoa(id)
}

// vmTemplate reads what a new machine inherits from a template.
func (c *Client) vmTemplate(ctx context.Context, node string, id int) (VMTemplate, error) {
	config, err := c.config(ctx, node, "vm", id)
	if err != nil {
		return VMTemplate{}, err
	}
	template := VMTemplate{ID: id, netModel: "virtio"}
	cores, _ := strconv.Atoi(config["cores"])
	sockets, _ := strconv.Atoi(config["sockets"])
	template.Cores = max(1, cores) * max(1, sockets)
	template.MemoryMB, _ = strconv.Atoi(config["memory"])
	if model, _, _ := strings.Cut(config["net0"], ","); model != "" {
		model, _, _ = strings.Cut(model, "=")
		if slices.Contains([]string{"virtio", "e1000", "e1000e", "rtl8139", "vmxnet3"}, model) {
			template.netModel = model
		}
	}
	for _, part := range strings.Split(config["net0"], ",") {
		switch name, value, _ := strings.Cut(part, "="); name {
		case "firewall":
			template.Firewall = value == "1"
		case "tag":
			template.VLAN, _ = strconv.Atoi(value)
		}
	}
	template.GuestAgent = AgentOn(config["agent"])
	// The disk it starts from: the first one in the boot order, or the first disk.
	var disks []string
	for name, value := range config {
		if !diskPattern.MatchString(name) {
			continue
		}
		if strings.Contains(value, "cloudinit") {
			template.CloudInit = true
		} else if !strings.Contains(value, "media=cdrom") {
			disks = append(disks, name)
		}
	}
	slices.Sort(disks)
	if order, found := strings.CutPrefix(config["boot"], "order="); found {
		for _, name := range strings.Split(order, ";") {
			if slices.Contains(disks, name) {
				template.disk = name
				break
			}
		}
	}
	if template.disk == "" && len(disks) > 0 {
		template.disk = disks[0]
	}
	if size := sizePattern.FindStringSubmatch(config[template.disk]); size != nil {
		n, _ := strconv.Atoi(size[1])
		switch size[2] {
		case "T":
			template.DiskGB = n << 10
		case "G":
			template.DiskGB = n
		default: // smaller than a gigabyte counts as one
			template.DiskGB = 1
		}
	}
	return template, nil
}

// CheckSpec checks what a person asked for against what the server has now,
// and tidies it. It only reads.
func (s *Service) CheckSpec(ctx context.Context, id int64, spec *Spec) error {
	spec.Name = strings.TrimSpace(spec.Name)
	spec.Address, spec.Gateway, spec.DNS = strings.TrimSpace(spec.Address), strings.TrimSpace(spec.Gateway), strings.TrimSpace(spec.DNS)
	spec.Login = strings.TrimSpace(spec.Login)
	spec.Disk, spec.NetModel = "", ""
	switch {
	case spec.Kind != "container" && spec.Kind != "vm":
		return ErrKind
	case spec.ID < 100 || spec.ID > 999999999:
		return ErrGuestID
	case !namePattern.MatchString(spec.Name):
		return ErrGuestName
	case spec.DiskGB < 2 || spec.DiskGB > 4096:
		return ErrDisk
	}
	if spec.Address == "" || strings.EqualFold(spec.Address, "dhcp") {
		spec.Address, spec.Gateway = "dhcp", ""
	} else {
		prefix, err := netip.ParsePrefix(spec.Address)
		if err != nil || !prefix.Addr().Is4() || prefix.Bits() < 8 || prefix.Bits() > 30 {
			return ErrAddressForm
		}
		spec.Address = prefix.String()
		gateway, err := netip.ParseAddr(spec.Gateway)
		if err != nil || !prefix.Masked().Contains(gateway) || gateway == prefix.Addr() {
			return ErrGateway
		}
		spec.Gateway = gateway.String()
	}
	if spec.DNS != "" {
		dns, err := netip.ParseAddr(spec.DNS)
		if err != nil || !dns.Is4() {
			return ErrDNS
		}
		spec.DNS = dns.String()
	}
	if strings.TrimSpace(spec.SSHKey) == "" {
		spec.SSHKey = ""
		if spec.Kind == "vm" {
			return ErrKeyNeeded
		}
	} else {
		// Read and written again, so that only a key in its usual form is passed on.
		key, _, _, rest, err := ssh.ParseAuthorizedKey([]byte(strings.TrimSpace(spec.SSHKey)))
		if err != nil || len(strings.TrimSpace(string(rest))) > 0 {
			return ErrSSHKey
		}
		spec.SSHKey = strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))
	}
	spec.HasPassword = spec.Password != ""
	if spec.Kind == "container" && spec.GuestAgent != nil {
		return ErrAgentKind
	}
	if spec.HasPassword && (utf8.RuneCountInString(spec.Password) < 12 || len(spec.Password) > 64 || !utf8.ValidString(spec.Password) ||
		strings.ContainsFunc(spec.Password, unicode.IsControl)) {
		return ErrPassword
	}
	if spec.Kind == "container" {
		spec.Login = ""
	} else if !loginPattern.MatchString(spec.Login) || spec.Login == "root" {
		return ErrLoginName
	}

	client, err := s.client(ctx, id)
	if err != nil {
		return err
	}
	defer client.Close()
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	options, err := client.createOptions(ctx)
	if err != nil {
		return saved(err)
	}
	at := slices.IndexFunc(options.Nodes, func(n CreateNode) bool { return n.Name == spec.Node })
	if at < 0 {
		return ErrNode
	}
	node := options.Nodes[at]
	storage := node.ContainerStorage
	if spec.Kind == "vm" {
		storage = node.VMStorage
	}
	switch {
	case !slices.Contains(node.Bridges, spec.Bridge):
		return ErrBridge
	case !slices.ContainsFunc(storage, func(c StorageChoice) bool { return c.Name == spec.Storage }):
		return ErrDiskStorage
	case spec.Cores < 1 || spec.Cores > max(1, node.CPUs):
		return ErrCores
	case spec.MemoryMB < 128 || node.MaxMemoryMB > 0 && spec.MemoryMB > node.MaxMemoryMB:
		return ErrMemory
	}
	if spec.Kind == "container" {
		if !slices.ContainsFunc(node.ContainerTemplates, func(t ContainerTemplate) bool { return t.Volume == spec.Template }) {
			return ErrNoTemplate
		}
	} else {
		at := slices.IndexFunc(node.VMTemplates, func(t VMTemplate) bool { return strconv.Itoa(t.ID) == spec.Template })
		if at < 0 {
			return ErrNoTemplate
		}
		template := node.VMTemplates[at]
		switch {
		case !template.CloudInit:
			return ErrNoCloudInit
		case template.disk == "":
			return ErrNoTemplate
		case spec.DiskGB < template.DiskGB:
			return ErrDiskSmaller
		}
		spec.Disk, spec.NetModel = template.disk, template.netModel
	}
	// The ID must be free in the whole cluster, also on nodes that are off.
	if _, err := client.guest(ctx, spec.ID); err == nil {
		return ErrIDTaken
	} else if !errors.Is(err, ErrNoGuest) {
		return saved(err)
	}
	return nil
}

// Mark is the line that a run writes into the notes of the guest it creates.
func Mark(word string) string { return "Created by IBRAMENU (run " + word + ")" }

// creating explains an error of a step that uses the create token.
func creating(err error) error {
	var refused forbidden
	if errors.As(err, &refused) {
		text := "Proxmox won't let the create token do this."
		if refused.reason != "" && refused.reason != "Forbidden" {
			text += " It said: " + refused.reason + "."
		}
		return CreateProblem(text + " Give the token's role the privilege it names, on that path or one above it.")
	}
	return saved(err)
}

// step sends one change with the create token. It returns the name of the
// task that Proxmox started, or "" if the change was made at once.
func (s *Service) step(ctx context.Context, id int64, method, path string, parameters url.Values) (string, error) {
	client, err := s.createClient(ctx, id)
	if err != nil {
		return "", err
	}
	defer client.Close()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var answer any
	if err := client.change(ctx, method, path, parameters, &answer); err != nil {
		return "", creating(err)
	}
	// Some changes are tasks on one version of Proxmox and immediate on another.
	if upid, ok := answer.(string); ok && strings.HasPrefix(upid, "UPID:") {
		return upid, nil
	}
	return "", nil
}

func (spec Spec) network() string {
	if spec.Address == "dhcp" {
		return "ip=dhcp"
	}
	return "ip=" + spec.Address + ",gw=" + spec.Gateway
}

// keys joins the person's key and one more, each on a line.
func keys(spec Spec, more string) string {
	return strings.TrimSpace(spec.SSHKey + "\n" + more)
}

// CreateContainer asks Proxmox to make the container of a checked spec.
// The container is never privileged. mark goes into its notes. setupKey is
// one more public key that may sign in, or "".
func (s *Service) CreateContainer(ctx context.Context, id int64, spec Spec, mark, setupKey string) (string, error) {
	parameters := url.Values{
		"vmid":         {strconv.Itoa(spec.ID)},
		"hostname":     {spec.Name},
		"ostemplate":   {spec.Template},
		"rootfs":       {spec.Storage + ":" + strconv.Itoa(spec.DiskGB)},
		"cores":        {strconv.Itoa(spec.Cores)},
		"memory":       {strconv.Itoa(spec.MemoryMB)},
		"net0":         {"name=eth0,bridge=" + spec.Bridge + "," + spec.network()},
		"unprivileged": {"1"},
		// Current Debian and Ubuntu need this to start their services.
		"features":    {"nesting=1"},
		"description": {mark},
	}
	if spec.DNS != "" {
		parameters.Set("nameserver", spec.DNS)
	}
	if all := keys(spec, setupKey); all != "" {
		parameters.Set("ssh-public-keys", all)
	}
	// The password of root, for the container's console in Proxmox.
	if spec.Password != "" {
		parameters.Set("password", spec.Password)
	}
	if spec.OnBoot {
		parameters.Set("onboot", "1")
	}
	return s.step(ctx, id, http.MethodPost, "/nodes/"+url.PathEscape(spec.Node)+"/lxc", parameters)
}

// CloneVM asks Proxmox to copy the template of a checked spec into a new,
// independent virtual machine.
func (s *Service) CloneVM(ctx context.Context, id int64, spec Spec, mark string) (string, error) {
	template, err := strconv.Atoi(spec.Template)
	if err != nil {
		return "", ErrNoTemplate
	}
	parameters := url.Values{"newid": {strconv.Itoa(spec.ID)}, "name": {spec.Name}, "full": {"1"}, "storage": {spec.Storage},
		"description": {mark}}
	return s.step(ctx, id, http.MethodPost, guestAPI(spec.Node, "vm", template)+"/clone", parameters)
}

// ConfigureVM gives a cloned machine its size, network and sign-in.
// setupKey is one more public key that may sign in, or "".
//
// The network card keeps the hardware address it has. Sent without one,
// Proxmox makes a new card with a new address, and a machine that is running
// loses its network until it is started again. It also keeps every other
// setting that the clone took from its template, such as the firewall and a
// VLAN tag: only the bridge is the person's choice.
func (s *Service) ConfigureVM(ctx context.Context, id int64, spec Spec, setupKey string) (string, error) {
	reading, err := s.client(ctx, id)
	if err != nil {
		return "", err
	}
	config, err := reading.config(ctx, spec.Node, "vm", spec.ID)
	reading.Close()
	if err != nil {
		return "", saved(err)
	}
	parameters := url.Values{
		"cores":     {strconv.Itoa(spec.Cores)},
		"memory":    {strconv.Itoa(spec.MemoryMB)},
		"net0":      {networkCard(config["net0"], spec.NetModel, spec.Bridge)},
		"ipconfig0": {spec.network()},
		"ciuser":    {spec.Login},
		// Proxmox wants the keys encoded once more, with %20 for a space.
		"sshkeys": {strings.ReplaceAll(url.QueryEscape(keys(spec, setupKey)), "+", "%20")},
		"onboot":  {map[bool]string{false: "0", true: "1"}[spec.OnBoot]},
	}
	if spec.DNS != "" {
		parameters.Set("nameserver", spec.DNS)
	}
	// Left out, Proxmox keeps the password that the machine already has.
	if spec.Password != "" {
		parameters.Set("cipassword", spec.Password)
	}
	// Only sent when it changes something, so that the options a template
	// has beside "enabled" stay as they are.
	if spec.GuestAgent != nil && *spec.GuestAgent != AgentOn(config["agent"]) {
		parameters.Set("agent", map[bool]string{false: "0", true: "1"}[*spec.GuestAgent])
	}
	return s.step(ctx, id, http.MethodPost, guestAPI(spec.Node, "vm", spec.ID)+"/config", parameters)
}

// AgentOn reports whether the "agent" setting of a virtual machine turns the
// QEMU guest agent on. Proxmox writes it as "1", "1,fstrim_cloned_disks=1"
// or "enabled=1".
func AgentOn(setting string) bool {
	for _, part := range strings.Split(setting, ",") {
		if part == "1" || part == "enabled=1" {
			return true
		}
	}
	return false
}

// networkCard is the first network card of a cloned machine, as Proxmox has
// it now, attached to bridge. A machine without a card gets a plain one.
func networkCard(now, model, bridge string) string {
	if now == "" {
		return model + ",bridge=" + bridge
	}
	parts := strings.Split(now, ",")
	placed := false
	for i, part := range parts {
		if strings.HasPrefix(part, "bridge=") {
			parts[i], placed = "bridge="+bridge, true
		}
	}
	if !placed {
		parts = append(parts, "bridge="+bridge)
	}
	return strings.Join(parts, ",")
}

// ForgetSetupKey leaves a machine with the person's key alone, so that
// Proxmox does not hand the temporary key out again when the machine is set
// up anew. It changes nothing else: the machine is running.
func (s *Service) ForgetSetupKey(ctx context.Context, id int64, spec Spec) (string, error) {
	return s.step(ctx, id, http.MethodPost, guestAPI(spec.Node, "vm", spec.ID)+"/config",
		url.Values{"sshkeys": {strings.ReplaceAll(url.QueryEscape(keys(spec, "")), "+", "%20")}})
}

// GrowDisk makes the disk of a cloned machine as large as asked. It returns
// done if the disk already has that size.
func (s *Service) GrowDisk(ctx context.Context, id int64, spec Spec) (upid string, done bool, err error) {
	reading, err := s.client(ctx, id)
	if err != nil {
		return "", false, err
	}
	defer reading.Close()
	now, err := reading.vmTemplate(ctx, spec.Node, spec.ID)
	if err != nil {
		return "", false, saved(err)
	}
	if now.disk != spec.Disk {
		return "", false, CreateProblem("The new machine doesn't have the disk " + spec.Disk + " of its template.")
	}
	if now.DiskGB >= spec.DiskGB {
		return "", true, nil
	}
	upid, err = s.step(ctx, id, http.MethodPut, guestAPI(spec.Node, "vm", spec.ID)+"/resize",
		url.Values{"disk": {spec.Disk}, "size": {strconv.Itoa(spec.DiskGB) + "G"}})
	return upid, false, err
}

// Power starts or stops a guest with the create token. action is "start" or "stop".
func (s *Service) Power(ctx context.Context, id int64, node, kind string, guest int, action string) (string, error) {
	if action != "start" && action != "stop" {
		return "", ErrAction
	}
	return s.step(ctx, id, http.MethodPost, guestAPI(node, kind, guest)+"/status/"+action, nil)
}

// Created describes a guest that a run may have made.
type Created struct {
	// Exists is false if Proxmox has no guest with the ID.
	Exists bool
	// Ours is true if the guest is where the run put it and carries its mark.
	Ours bool
	// Busy is true while Proxmox is still working on it.
	Busy    bool
	Running bool
}

// Find looks for the guest of a run. It only reads.
func (s *Service) Find(ctx context.Context, id int64, node, kind string, guest int, mark string) (Created, error) {
	client, err := s.client(ctx, id)
	if err != nil {
		return Created{}, err
	}
	defer client.Close()
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	found, err := client.guest(ctx, guest)
	if errors.Is(err, ErrNoGuest) {
		return Created{}, nil
	} else if err != nil {
		return Created{}, saved(err)
	}
	created := Created{Exists: true, Running: found.Status == "running"}
	if found.Node != node || found.Kind != kind || found.Template {
		return created, nil
	}
	config, err := client.config(ctx, node, kind, guest)
	if err != nil {
		return created, saved(err)
	}
	// The notes come back with other lines, if the person added some.
	created.Ours = mark != "" && slices.Contains(strings.Split(strings.ReplaceAll(config["description"], "\r", ""), "\n"), Mark(mark))
	created.Busy = config["lock"] != ""
	return created, nil
}

// Delete removes the guest of a run, with its disks. It refuses any guest
// that does not carry the mark of the run, or that is running.
func (s *Service) Delete(ctx context.Context, id int64, node, kind string, guest int, mark string) (string, error) {
	created, err := s.Find(ctx, id, node, kind, guest, mark)
	switch {
	case err != nil:
		return "", err
	case !created.Exists:
		return "", ErrNoGuest
	case !created.Ours:
		return "", ErrNotOurs
	case created.Running:
		return "", ErrRunning
	}
	return s.step(ctx, id, http.MethodDelete, guestAPI(node, kind, guest), nil)
}

// TaskState is how a task of Proxmox is doing.
type TaskState struct {
	Done, OK bool
	// Detail is what Proxmox said about a task that failed or had warnings.
	Detail string
}

// Task asks how a task is doing that the create token started.
func (s *Service) Task(ctx context.Context, id int64, node, upid string) (TaskState, error) {
	client, err := s.createClient(ctx, id)
	if err != nil {
		return TaskState{}, err
	}
	defer client.Close()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var task struct{ Status, ExitStatus string }
	if err := client.get(ctx, "/nodes/"+url.PathEscape(node)+"/tasks/"+url.PathEscape(upid)+"/status", &task); err != nil {
		return TaskState{}, saved(err)
	}
	switch {
	case task.Status != "stopped":
		return TaskState{}, nil
	case task.ExitStatus == "OK":
		return TaskState{Done: true, OK: true}, nil
	case strings.HasPrefix(task.ExitStatus, "WARNINGS"):
		return TaskState{Done: true, OK: true, Detail: "Proxmox finished with warnings. See its task history for details."}, nil
	}
	return TaskState{Done: true, Detail: fmt.Sprintf("Proxmox said: %s", clean(task.ExitStatus))}, nil
}

// Explain is what a history says about an error: its own words if they are
// meant for the person, and a pointer to the log otherwise.
func Explain(err error) string { return forLog(err) }

// CreateReady reports whether a server has a create token.
func (s *Service) CreateReady(ctx context.Context, id int64) error {
	client, err := s.createClient(ctx, id)
	if err != nil {
		return err
	}
	client.Close()
	return nil
}

// Setting reads one setting of a guest, such as "features". It only reads.
func (s *Service) Setting(ctx context.Context, id int64, node, kind string, guest int, name string) (string, error) {
	client, err := s.client(ctx, id)
	if err != nil {
		return "", err
	}
	defer client.Close()
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	config, err := client.config(ctx, node, kind, guest)
	return config[name], saved(err)
}

// ContainerAddress reads the IPv4 address that a running container has on
// its first network card. It is "" as long as the container has none.
func (s *Service) ContainerAddress(ctx context.Context, id int64, node string, guest int) (string, error) {
	client, err := s.client(ctx, id)
	if err != nil {
		return "", err
	}
	defer client.Close()
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	// Proxmox VE 8 answers with "inet", newer versions also with a list.
	var cards []struct {
		Name, Inet string
		Addresses  []struct {
			Address string `json:"ip-address"`
			Type    string `json:"ip-address-type"`
		} `json:"ip-addresses"`
	}
	if err := client.get(ctx, guestAPI(node, "container", guest)+"/interfaces", &cards); err != nil {
		return "", saved(err)
	}
	for _, card := range cards {
		if card.Name != "eth0" {
			continue
		}
		found := []string{card.Inet}
		for _, address := range card.Addresses {
			if address.Type == "inet" {
				found = append(found, address.Address)
			}
		}
		for _, text := range found {
			text, _, _ = strings.Cut(text, "/")
			if address, err := netip.ParseAddr(text); err == nil && address.Is4() && !address.IsLoopback() && !address.IsLinkLocalUnicast() {
				return address.String(), nil
			}
		}
	}
	return "", nil
}

// MachineAddress asks the QEMU guest agent of a running virtual machine for
// its IPv4 address. It is "" when the machine has no agent, the agent does
// not answer yet, or the read-only token may not ask it.
func (s *Service) MachineAddress(ctx context.Context, id int64, node string, guest int) string {
	client, err := s.client(ctx, id)
	if err != nil {
		return ""
	}
	defer client.Close()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var answer struct {
		Result []struct {
			Name      string
			Addresses []struct {
				Address string `json:"ip-address"`
				Type    string `json:"ip-address-type"`
			} `json:"ip-addresses"`
		}
	}
	if err := client.get(ctx, guestAPI(node, "vm", guest)+"/agent/network-get-interfaces", &answer); err != nil {
		return ""
	}
	for _, card := range answer.Result {
		for _, found := range card.Addresses {
			if found.Type != "ipv4" {
				continue
			}
			if address, err := netip.ParseAddr(found.Address); err == nil && address.Is4() && !address.IsLoopback() && !address.IsLinkLocalUnicast() {
				return address.String()
			}
		}
	}
	return ""
}

// Covered reports whether a backup job of the server covers a guest. It only reads.
func (s *Service) Covered(ctx context.Context, id int64, guest int) (bool, error) {
	inventory, err := s.Inventory(ctx, id)
	if err != nil {
		return false, err
	}
	if inventory.BackupProblem != "" {
		return false, CreateProblem(inventory.BackupProblem)
	}
	for _, g := range inventory.Guests {
		if g.ID == guest {
			return !g.NoBackup, nil
		}
	}
	return false, ErrNoGuest
}
