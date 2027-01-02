package ops

import (
	"fmt"
	"regexp"
)

// Names of the operations on Docker. The agent's root half talks to the
// Docker service of its own host through that host's local socket. The
// socket is never passed on: IBRAMENU can only ask for what is listed here.
const (
	DockerInfo       = "docker.info"
	DockerContainers = "docker.containers"
	DockerContainer  = "docker.container"
	DockerLogs       = "docker.logs"
	DockerImages     = "docker.images"
	DockerNetworks   = "docker.networks"
	DockerVolumes    = "docker.volumes"
	// DockerImageCheck asks the registries whether the images of this
	// host's containers have changed. Nothing is downloaded or changed.
	DockerImageCheck = "docker.images.check"

	DockerContainerAct  = "docker.container.act"
	DockerProjectAct    = "docker.project.act"
	DockerProjectUpdate = "docker.project.update"
	// DockerImagesRemove removes images that a person chose from the list
	// of those that nothing uses. It never touches a container or a volume.
	DockerImagesRemove = "docker.images.remove"
)

func init() {
	// Logs can hold what a container printed by mistake, such as a password.
	// A host that minds turns its Docker area off.
	for _, op := range []string{DockerInfo, DockerContainers, DockerContainer, DockerLogs, DockerImages, DockerNetworks, DockerVolumes, DockerImageCheck} {
		Catalogue[op] = Spec{Area: Docker, Min: ReadOnly}
	}
	for _, op := range []string{DockerContainerAct, DockerProjectAct, DockerProjectUpdate, DockerImagesRemove} {
		Catalogue[op] = Spec{Area: Docker, Min: Manage}
	}
}

// DockerFacts is the answer to docker.info.
type DockerFacts struct {
	// Installed is false when the host has no Docker socket. Running is
	// false when there is one and nothing answers on it.
	Installed bool   `json:"installed"`
	Running   bool   `json:"running"`
	Version   string `json:"version,omitempty"`
	// StorageDriver is how Docker keeps its images, such as "overlay2".
	// It matters inside an LXC, where some drivers are slow or do not work.
	StorageDriver string `json:"storageDriver,omitempty"`
	RootDir       string `json:"rootDir,omitempty"`
	// Compose is the version of the Compose plugin, or empty without one.
	// Without it, a project's images cannot be updated from IBRAMENU.
	Compose           string `json:"compose,omitempty"`
	Containers        int    `json:"containers"`
	ContainersRunning int    `json:"containersRunning"`
	Images            int    `json:"images"`
}

// Port is one port of a container.
type Port struct {
	// HostIP and Public are empty and 0 for a port that is not published.
	HostIP  string `json:"hostIp,omitempty"`
	Public  int    `json:"public,omitempty"`
	Private int    `json:"private"`
	Type    string `json:"type"` // "tcp", "udp", "sctp"
}

// Container is one container in a list.
type Container struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Image   string `json:"image"`   // as it was asked for, such as "nginx:1.27"
	ImageID string `json:"imageId"` // "sha256:…"
	// State is "running", "exited", "created", "paused", "restarting",
	// "removing" or "dead".
	State string `json:"state"`
	// Status is Docker's own words, such as "Up 3 hours (healthy)".
	Status string `json:"status"`
	// Health is "healthy", "unhealthy", "starting", or empty for a container
	// without a health check.
	Health string `json:"health,omitempty"`
	// Restarts is how often Docker started the container again by itself
	// since it was last started by hand. A container that keeps failing
	// shows "running" between two tries, and this number gives it away.
	// Agents before 3.0.0-preview.3 left it out of a list.
	Restarts int      `json:"restarts"`
	Created  int64    `json:"created"` // Unix time
	Ports    []Port   `json:"ports,omitempty"`
	Networks []string `json:"networks,omitempty"`
	// The Compose project that made the container, if one did.
	Project string `json:"project,omitempty"`
	Service string `json:"service,omitempty"`
	// ProjectDir and ProjectFiles are where that project's files were when
	// the container was made.
	ProjectDir   string `json:"projectDir,omitempty"`
	ProjectFiles string `json:"projectFiles,omitempty"`
}

// MaxContainers is the most containers that one answer lists.
const MaxContainers = 1000

// ContainerList is the answer to docker.containers.
type ContainerList struct {
	Containers []Container `json:"containers"`
	// Cut is true if there were more than MaxContainers.
	Cut bool `json:"cut,omitempty"`
}

var containerIDRE = regexp.MustCompile(`^[0-9a-f]{12,64}$`)

// ValidContainerID reports whether text is the ID of a container, in full
// or shortened as Docker shows it. Names are not accepted.
func ValidContainerID(text string) bool { return containerIDRE.MatchString(text) }

// ContainerRequest names one container.
type ContainerRequest struct {
	ID string `json:"id"`
}

func (p ContainerRequest) Validate() error {
	if !ValidContainerID(p.ID) {
		return fmt.Errorf("%q is not the ID of a container", p.ID)
	}
	return nil
}

// Mount is one folder or volume inside a container.
type Mount struct {
	Type string `json:"type"` // "bind", "volume", "tmpfs"
	// Source is the folder on the host, or the name of the volume.
	Source      string `json:"source"`
	Destination string `json:"destination"`
	ReadOnly    bool   `json:"readOnly,omitempty"`
}

// Attachment is one network that a container is on.
type Attachment struct {
	Network string `json:"network"`
	IP      string `json:"ip,omitempty"`
}

// ContainerDetail is the answer to docker.container: what helps to see why
// a container does not work. The container's environment and command are
// left out on purpose, because passwords are commonly kept there.
type ContainerDetail struct {
	Container
	ExitCode   int    `json:"exitCode"`
	Error      string `json:"error,omitempty"`
	OOMKilled  bool   `json:"oomKilled,omitempty"`
	StartedAt  string `json:"startedAt,omitempty"`  // as Docker writes it
	FinishedAt string `json:"finishedAt,omitempty"` // as Docker writes it
	// RestartPolicy is "no", "always", "unless-stopped" or "on-failure".
	RestartPolicy string `json:"restartPolicy,omitempty"`
	// FailingChecks is how many health checks failed in a row, and
	// HealthOutput is what the last one printed.
	FailingChecks int    `json:"failingChecks,omitempty"`
	HealthOutput  string `json:"healthOutput,omitempty"`
	Privileged    bool   `json:"privileged,omitempty"`
	// DockerSocket is true if the container can reach the host's Docker
	// socket, and so can control every container on the host.
	DockerSocket bool         `json:"dockerSocket,omitempty"`
	NetworkMode  string       `json:"networkMode,omitempty"`
	Mounts       []Mount      `json:"mounts,omitempty"`
	Attachments  []Attachment `json:"attachments,omitempty"`
}

// ContainerLogRequest names one container and how many of its latest log
// lines to read.
type ContainerLogRequest struct {
	ID    string `json:"id"`
	Lines int    `json:"lines"`
}

func (p ContainerLogRequest) Validate() error {
	if !ValidContainerID(p.ID) {
		return fmt.Errorf("%q is not the ID of a container", p.ID)
	}
	if p.Lines < 1 || p.Lines > MaxLogLines {
		return fmt.Errorf("the number of lines must be 1 to %d", MaxLogLines)
	}
	return nil
}

// ContainerLog is the answer to docker.logs.
type ContainerLog struct {
	ID string `json:"id"`
	// Text is the latest lines, oldest first, each with its time in front.
	Text string `json:"text"`
	// Cut is true if the start was left out because the text was too long.
	Cut bool `json:"cut"`
}

// Image is one image that the host keeps.
type Image struct {
	ID string `json:"id"`
	// Tags are its names, such as "nginx:1.27". An image without one is
	// left over from a build or an update.
	Tags    []string `json:"tags,omitempty"`
	Size    int64    `json:"size"`    // bytes
	Created int64    `json:"created"` // Unix time
	// UsedBy names the containers that were made from it.
	UsedBy []string `json:"usedBy,omitempty"`
	// KeptFor is the app from the catalogue that has a restore point which
	// goes back to this image. Such an image is never removed.
	KeptFor string `json:"keptFor,omitempty"`
}

// Unused reports whether nothing needs the image: no container was made
// from it, running or stopped, and no restore point goes back to it.
func (i Image) Unused() bool { return len(i.UsedBy) == 0 && i.KeptFor == "" }

// MaxRemoved is the most images that one request may remove.
const MaxRemoved = 500

// ImagesRemoveRequest removes these images, which a person saw in a list
// and chose. The agent removes only those that are still unused by then.
type ImagesRemoveRequest struct {
	IDs []string `json:"ids"` // each "sha256:…"
}

func (p ImagesRemoveRequest) Validate() error {
	if len(p.IDs) == 0 || len(p.IDs) > MaxRemoved {
		return fmt.Errorf("the list needs 1 to %d images", MaxRemoved)
	}
	seen := map[string]bool{}
	for _, id := range p.IDs {
		if !ValidDigest(id) {
			return fmt.Errorf("%q does not name an image", id)
		}
		if seen[id] {
			return fmt.Errorf("%s is named twice", id)
		}
		seen[id] = true
	}
	return nil
}

// MaxListed is the most images, networks or volumes that one answer lists.
const MaxListed = 2000

// ImageList is the answer to docker.images.
type ImageList struct {
	Images []Image `json:"images"`
	Cut    bool    `json:"cut,omitempty"`
}

// Network is one Docker network.
type Network struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Driver   string   `json:"driver"`
	Internal bool     `json:"internal,omitempty"`
	Subnets  []string `json:"subnets,omitempty"`
	// UsedBy names the containers that are on it.
	UsedBy []string `json:"usedBy,omitempty"`
}

// NetworkList is the answer to docker.networks.
type NetworkList struct {
	Networks []Network `json:"networks"`
	Cut      bool      `json:"cut,omitempty"`
}

// Volume is one Docker volume.
type Volume struct {
	Name       string `json:"name"`
	Driver     string `json:"driver"`
	Mountpoint string `json:"mountpoint,omitempty"`
	CreatedAt  string `json:"createdAt,omitempty"` // as Docker writes it
	// UsedBy names the containers that mount it.
	UsedBy []string `json:"usedBy,omitempty"`
}

// VolumeList is the answer to docker.volumes.
type VolumeList struct {
	Volumes []Volume `json:"volumes"`
	Cut     bool     `json:"cut,omitempty"`
}

// ImageState says whether a registry has a different image under a name
// that containers on this host were made from.
type ImageState struct {
	Image string `json:"image"` // such as "nginx:1.27"
	// State is "current", "update" (the registry has another image under
	// this name), or "unknown" with the reason in Detail.
	State  string `json:"state"`
	Detail string `json:"detail,omitempty"`
	// Digest is what the registry has now. An update is approved for
	// exactly this.
	Digest string `json:"digest,omitempty"`
	// Containers names the containers that use the image, and Projects the
	// Compose projects among them.
	Containers []string `json:"containers"`
	Projects   []string `json:"projects"`
}

// MaxChecked is the most images that one check asks the registries about.
const MaxChecked = 200

// ImageCheck is the answer to docker.images.check.
type ImageCheck struct {
	Images []ImageState `json:"images"`
}

// Things to do to a container, or to every container of a project.
const (
	ActStart   = "start"
	ActStop    = "stop"
	ActRestart = "restart"
)

func validAct(action string) error {
	if action != ActStart && action != ActStop && action != ActRestart {
		return fmt.Errorf("%q is not start, stop or restart", action)
	}
	return nil
}

// ContainerActRequest starts, stops or restarts one container.
type ContainerActRequest struct {
	ID     string `json:"id"`
	Action string `json:"action"`
}

func (p ContainerActRequest) Validate() error {
	if !ValidContainerID(p.ID) {
		return fmt.Errorf("%q is not the ID of a container", p.ID)
	}
	return validAct(p.Action)
}

var projectRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,100}$`)

// ValidProject reports whether text is the name of a Compose project.
func ValidProject(text string) bool { return projectRE.MatchString(text) }

// ProjectActRequest starts, stops or restarts the containers of one project.
type ProjectActRequest struct {
	Project string `json:"project"`
	Action  string `json:"action"`
}

func (p ProjectActRequest) Validate() error {
	if !ValidProject(p.Project) {
		return fmt.Errorf("%q is not the name of a Compose project", p.Project)
	}
	return validAct(p.Action)
}

// ApprovedImage is one image at the exact content that a person approved.
type ApprovedImage struct {
	Image  string `json:"image"`
	Digest string `json:"digest"`
}

var (
	// A name with an optional registry, folders and tag. No digest: an
	// image that is pinned to its content has no updates.
	imageRE  = regexp.MustCompile(`^[a-z0-9]([a-z0-9._:/-]{0,250}[a-z0-9])?(:[A-Za-z0-9_][A-Za-z0-9_.-]{0,127})?$`)
	digestRE = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
)

// ValidImage reports whether text is the name of an image as a container is
// made from it.
func ValidImage(text string) bool { return imageRE.MatchString(text) }

// ValidDigest reports whether text names the content of an image.
func ValidDigest(text string) bool { return digestRE.MatchString(text) }

// MaxApproved is the most images that one update of a project may name.
const MaxApproved = 50

// ProjectUpdateRequest downloads the approved images of one Compose project
// and makes its containers again from them.
type ProjectUpdateRequest struct {
	Project string          `json:"project"`
	Images  []ApprovedImage `json:"images"`
}

func (p ProjectUpdateRequest) Validate() error {
	if !ValidProject(p.Project) {
		return fmt.Errorf("%q is not the name of a Compose project", p.Project)
	}
	if len(p.Images) == 0 || len(p.Images) > MaxApproved {
		return fmt.Errorf("the list needs 1 to %d images", MaxApproved)
	}
	seen := map[string]bool{}
	for _, image := range p.Images {
		if !ValidImage(image.Image) {
			return fmt.Errorf("%q is not the name of an image", image.Image)
		}
		if !ValidDigest(image.Digest) {
			return fmt.Errorf("%q does not name the content of an image", image.Digest)
		}
		if seen[image.Image] {
			return fmt.Errorf("%s is in the list twice", image.Image)
		}
		seen[image.Image] = true
	}
	return nil
}
