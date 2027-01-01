package proxmox_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/ibracorp/ibramenu/platform/internal/proxmox"
	"github.com/ibracorp/ibramenu/platform/internal/proxmox/proxmoxtest"
)

func TestTemplateCatalogue(t *testing.T) {
	f := newFixture(t)
	id := f.connect(t, false)
	if _, err := f.service.TemplateCatalogue(t.Context(), id, "pve1"); !errors.Is(err, proxmox.ErrCreateOff) {
		t.Fatalf("without a create token: got %v, want ErrCreateOff", err)
	}
	if _, err := f.service.SetCreateToken(t.Context(), id, proxmoxtest.CreateTokenID, proxmoxtest.CreateSecret, false); err != nil {
		t.Fatal(err)
	}
	got, err := f.service.TemplateCatalogue(t.Context(), id, "pve1")
	if err != nil {
		t.Fatal(err)
	}
	// The role of the setup command has no privilege to download, and the
	// answer carries the command that adds it.
	if got.CanDownload || got.Command != "pveum role modify IbramenuCreate --append 1 --privs Datastore.AllocateTemplate" {
		t.Errorf("can download %v, command %q", got.CanDownload, got.Command)
	}
	if !slices.Equal(got.Storage, []string{"local"}) {
		t.Errorf("storage for templates: %v, want only local", got.Storage)
	}
	// Plain systems first, then the rest, each by name. The news entry of
	// Proxmox's list is no template.
	var names []string
	for _, one := range got.Templates {
		names = append(names, one.Section+" "+one.Template)
	}
	want := []string{
		"system alpine-3.22-default_20250617_amd64.tar.xz",
		"system debian-12-standard_12.12-1_amd64.tar.zst",
		"system debian-13-standard_13.1-2_amd64.tar.zst",
		"system rockylinux-10-default_20251001_amd64.tar.xz",
		"system ubuntu-24.04-standard_24.04-2_amd64.tar.zst",
		"mail proxmox-mail-gateway-9.0-standard_9.0-1_amd64.tar.zst",
		"turnkeylinux debian-12-turnkey-nextcloud_18.1-1_amd64.tar.gz",
	}
	if !slices.Equal(names, want) {
		t.Errorf("templates:\n got %v\nwant %v", names, want)
	}
	if first := got.Templates[2]; first.OS != "debian-13" || first.Version != "13.1-2" || first.Headline != "Debian 13 Trixie (standard)" {
		t.Errorf("details of a template: %+v", first)
	}

	// A file name that could leave the folder, or that is no file name, is left out.
	f.fake.Appliances = append(f.fake.Appliances, map[string]any{"template": "../../etc/passwd", "type": "lxc", "section": "system"},
		map[string]any{"template": "a b.tar.zst", "type": "lxc", "section": "system"})
	if got, err = f.service.TemplateCatalogue(t.Context(), id, "pve1"); err != nil || len(got.Templates) != len(want) {
		t.Errorf("odd names: %d templates, %v", len(got.Templates), err)
	}

	// Proxmox also lists templates for ARM, which can't start on a node. Neither
	// is offered, whether the list names the processor or only the file does.
	f.fake.Appliances = append(f.fake.Appliances,
		map[string]any{"template": "alpine-3.23-default_20260116_arm64.tar.xz", "type": "lxc", "section": "system", "architecture": "arm64"},
		map[string]any{"template": "debian-13-standard_13.1-2_arm64.tar.zst", "type": "lxc", "section": "system"})
	if got, err = f.service.TemplateCatalogue(t.Context(), id, "pve1"); err != nil || len(got.Templates) != len(want) {
		t.Errorf("templates for another processor: %d templates, %v", len(got.Templates), err)
	}
	if _, err := f.service.DownloadTemplate(t.Context(), id, "pve1", "local", "alpine-3.23-default_20260116_arm64.tar.xz", "admin"); !errors.Is(err, proxmox.ErrNoAppliance) {
		t.Errorf("downloading a template for ARM: got %v, want ErrNoAppliance", err)
	}

	f.fake.WithTemplateDownload()
	if got, err = f.service.TemplateCatalogue(t.Context(), id, "pve1"); err != nil || !got.CanDownload {
		t.Errorf("with the privilege: can download %v, %v", got.CanDownload, err)
	}
	// A token with that privilege is not one that "can do more than IBRAMENU needs".
	if _, err := f.service.SetCreateToken(t.Context(), id, proxmoxtest.CreateTokenID, proxmoxtest.CreateSecret, false); err != nil {
		t.Errorf("a create token that may download templates was not accepted: %v", err)
	}
	for _, node := range []string{"pve2", "nowhere", "../pve1", ""} {
		if _, err := f.service.TemplateCatalogue(t.Context(), id, node); !errors.Is(err, proxmox.ErrTemplateNode) {
			t.Errorf("node %q: got %v, want ErrTemplateNode", node, err)
		}
	}
}

func TestDownloadTemplate(t *testing.T) {
	f := newFixture(t)
	id := f.connect(t, false)
	const alpine, debian = "alpine-3.22-default_20250617_amd64.tar.xz", "debian-13-standard_13.1-2_amd64.tar.zst"
	download := func(node, storage, template string) error {
		_, err := f.service.DownloadTemplate(t.Context(), id, node, storage, template, "Ada")
		return err
	}
	if err := download("pve1", "local", alpine); !errors.Is(err, proxmox.ErrCreateOff) {
		t.Fatalf("without a create token: got %v, want ErrCreateOff", err)
	}
	if _, err := f.service.SetCreateToken(t.Context(), id, proxmoxtest.CreateTokenID, proxmoxtest.CreateSecret, false); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name                    string
		node, storage, template string
		want                    error
	}{
		{"a node that is off", "pve2", "local", alpine, proxmox.ErrTemplateNode},
		{"a node that does not exist", "pve9", "local", alpine, proxmox.ErrTemplateNode},
		{"a path as the node", "pve1/../pve2", "local", alpine, proxmox.ErrTemplateNode},
		{"storage that holds no templates", "pve1", "backups", alpine, proxmox.ErrTemplateStorage},
		{"storage that does not exist", "pve1", "nowhere", alpine, proxmox.ErrTemplateStorage},
		{"a path as the storage", "pve1", "local/../x", alpine, proxmox.ErrTemplateStorage},
		{"a template Proxmox does not offer", "pve1", "local", "windows-11.tar.zst", proxmox.ErrNoAppliance},
		{"a path as the template", "pve1", "local", "../../etc/passwd", proxmox.ErrNoAppliance},
		{"an address as the template", "pve1", "local", "https://example.com/x.tar.zst", proxmox.ErrNoAppliance},
		{"the news entry of the list", "pve1", "local", "pve-web-news", proxmox.ErrNoAppliance},
		{"a template that is already there", "pve1", "local", debian, proxmox.ErrTemplateExists},
	} {
		if err := download(tt.node, tt.storage, tt.template); !errors.Is(err, tt.want) {
			t.Errorf("%s: got %v, want %v", tt.name, err, tt.want)
		}
	}
	if len(f.fake.Tasks()) != 0 {
		t.Fatal("Proxmox was asked to do something that should have been refused")
	}
	// Nothing that was typed wrongly is written to the audit log.
	for _, line := range f.auditLog(t) {
		if strings.Contains(line, "passwd") || strings.Contains(line, "example.com") {
			t.Errorf("the audit log holds what was typed: %s", line)
		}
	}

	// The role of the setup command can't download: Proxmox refuses, and the
	// job says which privilege is missing.
	if err := download("pve1", "local", alpine); !errors.Is(err, proxmox.ErrTemplateRight) {
		t.Fatalf("without the privilege: got %v, want ErrTemplateRight", err)
	}
	jobs, err := f.service.Jobs(t.Context(), id)
	if err != nil || len(jobs) != 1 || jobs[0].State != "failed" || !strings.Contains(jobs[0].Detail, "Datastore.AllocateTemplate") {
		t.Fatalf("the refused download: %+v, %v", jobs, err)
	}

	f.fake.WithTemplateDownload()
	job, err := f.service.DownloadTemplate(t.Context(), id, "pve1", "local", alpine, "Ada")
	if err != nil {
		t.Fatal(err)
	}
	if job.Action != "download-template" || job.Subject != alpine+" to local on pve1" || job.GuestID != 0 || job.State != "running" {
		t.Errorf("the job: %+v", job)
	}
	tasks := f.fake.Tasks()
	if len(tasks) != 1 || tasks[0].Action != "download" || tasks[0].Node != "pve1" ||
		tasks[0].Parameters["storage"] != "local" || tasks[0].Parameters["template"] != alpine || len(tasks[0].Parameters) != 2 {
		t.Fatalf("what Proxmox was asked: %+v", tasks)
	}
	// One download at a time on a server.
	if err := download("pve1", "local", "debian-12-standard_12.12-1_amd64.tar.zst"); !errors.Is(err, proxmox.ErrTemplateBusy) {
		t.Errorf("a second download: got %v, want ErrTemplateBusy", err)
	}
	// A guest can still be acted on meanwhile: the download belongs to no guest.
	if _, err := f.service.SetActionToken(t.Context(), id, proxmoxtest.ActionTokenID, proxmoxtest.ActionSecret, false); err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.Act(t.Context(), id, 101, proxmox.Order{Action: "start"}, "Ada"); err != nil {
		t.Errorf("starting a guest during a download: %v", err)
	}
	// A download is not something Act does.
	if _, err := f.service.Act(t.Context(), id, 100, proxmox.Order{Action: "download-template"}, "Ada"); !errors.Is(err, proxmox.ErrAction) {
		t.Errorf("a download through Act: got %v, want ErrAction", err)
	}

	// The job is followed with the create token, and the template is there afterwards.
	f.fake.Finish("OK")
	f.service.CheckJobs(t.Context())
	if got, err := f.service.JobByID(t.Context(), job.ID); err != nil || got.State != "ok" {
		t.Fatalf("after the download: %+v, %v", got, err)
	}
	options, err := f.service.CreateOptions(t.Context(), id)
	if err != nil || !slices.ContainsFunc(options.Nodes[0].ContainerTemplates, func(c proxmox.ContainerTemplate) bool { return c.Volume == "local:vztmpl/"+alpine }) {
		t.Errorf("the new template is not offered for a new container: %+v, %v", options.Nodes, err)
	}
	if err := download("pve1", "local", alpine); !errors.Is(err, proxmox.ErrTemplateExists) {
		t.Errorf("the same template again: got %v, want ErrTemplateExists", err)
	}

	log := strings.Join(f.auditLog(t), "\n")
	for _, want := range []string{
		"Ada | download template | pve, " + alpine + " to local on pve1 | requested",
		"Ada | download template | pve, " + alpine + " to local on pve1 | ok",
		"Ada | download template | pve | refused: ",
	} {
		if !strings.Contains(log, want) {
			t.Errorf("the audit log lacks %q:\n%s", want, log)
		}
	}
}
