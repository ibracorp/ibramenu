package proxmox

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
)

// templateRight is the one privilege that downloading a container template
// needs. It is not part of the role for creating unless the person asks for
// it, because it also lets a token add and remove templates and ISO images.
const templateRight = "Datastore.AllocateTemplate"

// TemplateRoleCommand adds the privilege to the role that the setup command
// makes. It works on a stock Proxmox node, as root.
const TemplateRoleCommand = "pveum role modify " + createRole + " --append 1 --privs " + templateRight

var (
	ErrNoAppliance      = CreateProblem("Proxmox doesn't offer a template with this name. Refresh the list and choose again.")
	ErrTemplateStorage  = CreateProblem("This storage can't hold container templates on this node. Choose one that allows them.")
	ErrTemplateBusy     = CreateProblem("Another template is still downloading on this server. Wait for it to finish.")
	ErrTemplateRight    = CreateProblem("Proxmox won't let the create token download templates. It needs the " + templateRight + " privilege on the storage, or on the path /storage.")
	ErrTemplateNode     = CreateProblem("This node isn't online, so nothing can be downloaded to it right now.")
	ErrTemplateExists   = CreateProblem("This template is already on that storage.")
	templateFilePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]{0,200}$`)
	// The processor that a template's file name ends in, when it is not amd64.
	otherProcessorPattern = regexp.MustCompile(`[_-](arm64|aarch64|armhf|armel|riscv64|ppc64el|s390x|i386)\.`)
)

// forOtherProcessor reports whether a container template was built for a
// processor that a Proxmox VE node doesn't have. Proxmox VE runs on amd64
// only, but its list also offers templates for ARM. A container made from
// one is created without complaint and then can't start ("Exec format
// error"), as the first test on a real node showed. architecture is what
// Proxmox's list says, and is empty for a template that is already on a
// storage, where only the file name can tell.
func forOtherProcessor(architecture, file string) bool {
	if architecture != "" {
		return architecture != "amd64"
	}
	return otherProcessorPattern.MatchString(file)
}

// Appliance is a container template that Proxmox offers for download.
type Appliance struct {
	// Template is the name of its file, such as debian-13-standard_13.1-2_amd64.tar.zst.
	Template string `json:"template"`
	OS       string `json:"os"`
	Version  string `json:"version"`
	// Section is "system" for the plain operating systems, and "turnkeylinux"
	// or "mail" for images that come with an application.
	Section  string `json:"section"`
	Headline string `json:"headline"`
}

// TemplateCatalogue is what a node can download, and where to.
type TemplateCatalogue struct {
	// CanDownload is false while the create token lacks the privilege.
	CanDownload bool `json:"canDownload"`
	// Command adds the privilege to the role of the setup command.
	Command string `json:"command"`
	// Storage are the storages of the node that can hold templates.
	Storage   []string    `json:"storage"`
	Templates []Appliance `json:"templates"`
}

// appliances reads the templates that a node offers, plain systems first.
func (c *Client) appliances(ctx context.Context, node string) ([]Appliance, error) {
	var list []struct{ Template, Type, OS, Version, Section, Headline, Architecture string }
	if err := c.get(ctx, "/nodes/"+url.PathEscape(node)+"/aplinfo", &list); err != nil {
		return nil, err
	}
	found := []Appliance{}
	for _, one := range list {
		if one.Type != "lxc" || !templateFilePattern.MatchString(one.Template) || forOtherProcessor(one.Architecture, one.Template) {
			continue
		}
		found = append(found, Appliance{Template: one.Template, OS: clean(one.OS), Version: clean(one.Version),
			Section: clean(one.Section), Headline: clean(one.Headline)})
	}
	slices.SortFunc(found, func(a, b Appliance) int {
		return cmp.Or(cmp.Compare(b2i(a.Section != "system"), b2i(b.Section != "system")),
			cmp.Compare(a.Section, b.Section), cmp.Compare(a.Template, b.Template))
	})
	return found, nil
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// templateStorage lists the storages of a node that can hold templates, and
// reports whether the node is online.
func templateStorage(resources []resource, node string) (storage []string, online bool) {
	storage = []string{}
	for _, r := range resources {
		switch {
		case r.Type == "node" && r.Node == node:
			online = r.Status == "online"
		case r.Type == "storage" && r.Node == node && r.Status == "available" && hasContent(r, "vztmpl") && storagePattern.MatchString(r.Storage):
			storage = append(storage, r.Storage)
		}
	}
	slices.Sort(storage)
	return storage, online
}

// TemplateCatalogue reads which container templates a node can download. It
// only reads: the list with the read-only token, and what the create token
// may do with the create token.
func (s *Service) TemplateCatalogue(ctx context.Context, id int64, node string) (TemplateCatalogue, error) {
	if !nodePattern.MatchString(node) {
		return TemplateCatalogue{}, ErrTemplateNode
	}
	reading, err := s.client(ctx, id)
	if err != nil {
		return TemplateCatalogue{}, err
	}
	defer reading.Close()
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	var resources []resource
	if err := reading.get(ctx, "/cluster/resources", &resources); err != nil {
		return TemplateCatalogue{}, saved(err)
	}
	catalogue := TemplateCatalogue{Command: TemplateRoleCommand}
	var online bool
	if catalogue.Storage, online = templateStorage(resources, node); !online {
		return TemplateCatalogue{}, ErrTemplateNode
	}
	if catalogue.Templates, err = reading.appliances(ctx, node); err != nil {
		return TemplateCatalogue{}, saved(err)
	}
	creator, err := s.createClient(ctx, id)
	if err != nil {
		return TemplateCatalogue{}, err
	}
	defer creator.Close()
	_, changing, err := creator.Rights(ctx)
	if err != nil {
		return TemplateCatalogue{}, saved(err)
	}
	catalogue.CanDownload = slices.Contains(changing, templateRight)
	return catalogue, nil
}

// DownloadTemplate asks a node to download a container template to one of
// its storages, for user. Proxmox fetches it from its own list and checks
// its checksum. It returns as soon as Proxmox has accepted the task, and
// Watch follows the job from then on.
func (s *Service) DownloadTemplate(ctx context.Context, id int64, node, storage, template, user string) (Job, error) {
	const action = "download-template"
	c, err := s.connection(ctx, id)
	if err != nil {
		return Job{}, err
	}
	subject := template + " to " + storage + " on " + node
	target := targetText(c.Address, "", 0, "", action, subject)
	refuse := func(err error) (Job, error) {
		if !nodePattern.MatchString(node) || !storagePattern.MatchString(storage) || !templateFilePattern.MatchString(template) {
			target = c.Address // what was typed is not written down
		}
		s.audit(ctx, user, actions[action].audit, target, "refused: "+forLog(err))
		return Job{}, err
	}
	switch {
	case !nodePattern.MatchString(node):
		return refuse(ErrTemplateNode)
	case !storagePattern.MatchString(storage):
		return refuse(ErrTemplateStorage)
	case !templateFilePattern.MatchString(template):
		return refuse(ErrNoAppliance)
	}
	creator, err := s.createClient(ctx, id)
	if err != nil {
		return refuse(err)
	}
	defer creator.Close()
	reading, err := s.client(ctx, id)
	if err != nil {
		return refuse(err)
	}
	defer reading.Close()
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	// What the node offers and where it can keep it comes from Proxmox.
	var resources []resource
	if err := reading.get(ctx, "/cluster/resources", &resources); err != nil {
		return refuse(saved(err))
	}
	places, online := templateStorage(resources, node)
	if !online {
		return refuse(ErrTemplateNode)
	}
	if !slices.Contains(places, storage) {
		return refuse(ErrTemplateStorage)
	}
	offered, err := reading.appliances(ctx, node)
	if err != nil {
		return refuse(saved(err))
	}
	if !slices.ContainsFunc(offered, func(a Appliance) bool { return a.Template == template }) {
		return refuse(ErrNoAppliance)
	}
	var have []struct{ VolID string }
	if err := reading.get(ctx, "/nodes/"+url.PathEscape(node)+"/storage/"+storage+"/content?content=vztmpl", &have); err == nil {
		for _, one := range have {
			if one.VolID == storage+":vztmpl/"+template {
				return refuse(ErrTemplateExists)
			}
		}
	}

	// From here on the job is finished even if the person's browser goes away.
	ctx, cancel = context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	job, err := s.begin(ctx, Job{ConnectionID: id, Address: c.Address, User: user, Action: action, Subject: subject}, node)
	if errors.Is(err, ErrBusy) {
		return refuse(ErrTemplateBusy)
	} else if err != nil {
		return Job{}, err
	}
	var upid string
	err = creator.change(ctx, http.MethodPost, "/nodes/"+url.PathEscape(node)+"/aplinfo",
		url.Values{"storage": {storage}, "template": {template}}, &upid)
	if err == nil && !strings.HasPrefix(upid, "UPID:") {
		err = ErrNotProxmox
	}
	if err != nil {
		var refused forbidden
		if errors.As(err, &refused) && strings.Contains(refused.reason, templateRight) {
			err = ErrTemplateRight
		} else {
			err = creating(err)
		}
		return Job{}, s.notAccepted(ctx, job, target, err)
	}
	return s.accepted(ctx, job, upid, target, "requested")
}
