import { useEffect, useState } from "react";
import {
  checkImages,
  getDockerImages,
  getDockerNetworks,
  getDockerVolumes,
  removeImages,
  updateProject,
  type DockerImage,
  type DockerNetwork,
  type DockerVolume,
  type HostJob,
  type ImageState,
} from "./api";
import { formatBytes, formatTime } from "./format";
import { Question } from "./Question";
import { fewRows, matches, NoMatch, SortHeading, TableTools, useSort } from "./TableTools";

type Shown =
  | { kind: "images"; images: DockerImage[] }
  | { kind: "networks"; networks: DockerNetwork[] }
  | { kind: "volumes"; volumes: DockerVolume[] }
  | { kind: "updates"; images: ImageState[] };

const usedBy = (names?: string[]) => (names && names.length > 0 ? names.join(", ") : "Nothing");

/** The images, networks and volumes of one Linux server's Docker, and the check for image updates. */
export function DockerResources({
  id,
  name,
  canUpdate,
  canRemove,
  whyNot,
  busy,
  onStarted,
}: {
  /** Whether images that nothing uses can be removed from here. */
  canRemove: boolean;
  id: number;
  name: string;
  /** Whether a project's images can be updated from here. If not, whyNot says why. */
  canUpdate: boolean;
  whyNot: string;
  busy: boolean;
  onStarted: (job: HostJob) => void;
}) {
  const [shown, setShown] = useState<Shown>();
  const [problem, setProblem] = useState("");
  const [asking, setAsking] = useState("");
  const [removing, setRemoving] = useState(false);
  const [loading, setLoading] = useState("");

  async function show(kind: Shown["kind"]) {
    setLoading(kind);
    setProblem("");
    setAsking("");
    setRemoving(false);
    try {
      if (kind === "images") setShown({ kind, images: await getDockerImages(id) });
      else if (kind === "networks") setShown({ kind, networks: await getDockerNetworks(id) });
      else if (kind === "volumes") setShown({ kind, volumes: await getDockerVolumes(id) });
      else setShown({ kind, images: await checkImages(id) });
    } catch (error) {
      setShown(undefined);
      setProblem((error as Error).message);
    } finally {
      setLoading("");
    }
  }

  async function update(project: string, images: ImageState[]) {
    setProblem("");
    try {
      onStarted(
        await updateProject(
          id,
          project,
          images.map((image) => ({ image: image.image, digest: image.digest ?? "" })),
        ),
      );
      setAsking("");
      setShown(undefined);
    } catch (error) {
      setProblem((error as Error).message);
    }
  }

  // What was typed in the search box above the open list. A new list starts without it.
  const [words, setWords] = useState("");
  const shownKind = shown?.kind;
  useEffect(() => setWords(""), [shownKind]);
  /** The search box for a list, once the list is long enough to need one. */
  const search = (label: string, found: number, total: number) =>
    total > fewRows && <TableTools label={label} words={words} onWords={setWords} shown={found} total={total} />;
  const imageName = (image: { tags?: string[]; id: string }) =>
    image.tags && image.tags.length > 0 ? image.tags.join(", ") : `No name (${image.id.replace("sha256:", "").slice(0, 12)})`;
  const checked =
    shown?.kind === "updates"
      ? shown.images.filter((image) =>
          matches(words, image.image, image.containers.join(" "), image.state === "update" ? "Update available" : image.state === "current" ? "Up to date" : "Unknown"),
        )
      : [];
  const imageSort = useSort<DockerImage>(`images ${id}`, {
    Image: imageName,
    Size: (image) => image.size,
    Built: (image) => image.created || undefined,
  });
  const networkSort = useSort<DockerNetwork>(`networks ${id}`, { Network: (network) => network.name, Type: (network) => network.driver });
  const volumeSort = useSort<DockerVolume>(`volumes ${id}`, { Volume: (volume) => volume.name, "Path on the server": (volume) => volume.mountpoint });
  const images = imageSort.sorted(shown?.kind === "images" ? shown.images.filter((image) => matches(words, imageName(image), image.usedBy?.join(" "))) : []);
  const networks = networkSort.sorted(
    shown?.kind === "networks"
      ? shown.networks.filter((network) => matches(words, network.name, network.driver, network.subnets?.join(" "), network.usedBy?.join(" ")))
      : [],
  );
  const volumes = volumeSort.sorted(
    shown?.kind === "volumes" ? shown.volumes.filter((volume) => matches(words, volume.name, volume.mountpoint, volume.usedBy?.join(" "))) : [],
  );
  // An image is unused when no container was made from it, running or stopped, and no restore
  // point goes back to it. The server checks the same again before it removes anything.
  const unused = shown?.kind === "images" ? shown.images.filter((image) => !image.usedBy?.length && !image.keptFor) : [];
  const unusedSize = unused.reduce((sum, image) => sum + image.size, 0);
  const none = (what: string) => <NoMatch what={what} onClear={() => setWords("")} />;
  const updates = shown?.kind === "updates" ? shown.images.filter((image) => image.state === "update") : [];
  const projects = [...new Set(updates.flatMap((image) => image.projects))].sort();
  const forProject = (project: string) => updates.filter((image) => image.projects.includes(project));
  const button = (kind: Shown["kind"], words: string) => (
    <button type="button" aria-expanded={shown?.kind === kind} aria-disabled={loading !== ""} onClick={() => !loading && void show(kind)}>
      {words}
    </button>
  );

  return (
    <>
      <div className="row">
        {button("updates", "Check for image updates")}
        {button("images", "Images")}
        {button("networks", "Networks")}
        {button("volumes", "Volumes")}
      </div>
      {loading && <p role="status" className="working">{loading === "updates" ? "Checking the registries…" : "Loading…"}</p>}
      {problem && (
        <p role="alert" className="bad">
          {problem}
        </p>
      )}
      {shown?.kind === "updates" && (
        <>
          <h4>Image updates on {name}</h4>
          <p className={updates.length > 0 ? "bad" : "muted"}>
            {shown.images.length === 0
              ? "This server has no containers, so there's nothing to check."
              : updates.length === 0
                ? "All container images on this server are up to date."
                : `${updates.length === 1 ? "One image has" : `${updates.length} images have`} an update.`}{" "}
            Checked against the registries just now. Nothing was downloaded or changed.
          </p>
          {search("Search images", checked.length, shown.images.length)}
          {shown.images.length > 0 && checked.length === 0 && none("images")}
          {checked.length > 0 && (
            <div className="scroll">
              <table aria-label="Image updates">
                <thead>
                  <tr>
                    <th scope="col">Image</th>
                    <th scope="col">Result</th>
                    <th scope="col">Used by</th>
                  </tr>
                </thead>
                <tbody>
                  {checked.map((image) => (
                    <tr key={`${image.image} ${image.containers.join(" ")}`}>
                      <th scope="row" className="wrap">
                        {image.image}
                      </th>
                      <td className={image.state === "update" ? "bad wrap" : image.state === "current" ? "good" : "wrap"}>
                        {image.state === "update"
                          ? "Update available"
                          : image.state === "current"
                            ? "Up to date"
                            : `Unknown. ${image.detail ?? ""}`}
                      </td>
                      <td className="wrap">{usedBy(image.containers)}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
          {updates.length > 0 && !canUpdate && whyNot && <p className="muted">{whyNot}</p>}
          {updates.some((image) => image.projects.length === 0) && (
            <p className="muted">
              Containers without a Compose project can't be updated from here, because only a Compose file says how to recreate them.
            </p>
          )}
          {canUpdate && projects.length > 0 && (
            <div className="row">
              {projects.map((project) => (
                <button
                  key={project}
                  type="button"
                  aria-label={`Update the images of ${project}`}
                  aria-disabled={busy}
                  onClick={() => !busy && setAsking(project)}
                >
                  Update {project}
                </button>
              ))}
            </div>
          )}
          {asking && (
            <>
              <p>
                Update {forProject(asking).map((image) => image.image).join(", ")} in the Compose project {asking} on {name}?
                Compose pulls the images and recreates their containers, which are briefly unavailable. Volumes and folders are kept. Changes made to the Compose file since then take effect too. If a registry's image changes meanwhile, nothing is changed.
              </p>
              <div className="row">
                <button type="button" onClick={() => void update(asking, forProject(asking))}>
                  Yes, update
                </button>
                <button type="button" onClick={() => setAsking("")}>
                  Cancel
                </button>
              </div>
            </>
          )}
        </>
      )}
      {shown?.kind === "images" && (
        <>
          <h4>Images on {name}</h4>
          <p className="muted">
            {shown.images.length} images, {formatBytes(shown.images.reduce((sum, image) => sum + image.size, 0))} in total, before shared layers are counted once. Largest first.
          </p>
          {unused.length > 0 && (
            <div className="row">
              <p>
                {unused.length === 1 ? "One image isn't" : `${unused.length} images aren't`} used by any container: {formatBytes(unusedSize)}.
              </p>
              {canRemove && !removing && (
                <button type="button" aria-disabled={busy} onClick={() => !busy && setRemoving(true)}>
                  Remove unused images
                </button>
              )}
            </div>
          )}
          {removing && (
            <Question
              title={`Remove ${unused.length === 1 ? "this unused image" : `these ${unused.length} unused images`} from ${name}?`}
              warning="No container and no volume is touched. An image that something needs later is downloaded again."
              yes="Yes, remove"
              danger
              onCancel={() => setRemoving(false)}
              onYes={async () => {
                onStarted(await removeImages(id, unused.map((image) => image.id)));
                setRemoving(false);
                setShown(undefined);
              }}
            >
              <ul className="going">
                {unused.slice(0, 12).map((image) => (
                  <li key={image.id} className="wrap">
                    {imageName(image)}, {formatBytes(image.size)}
                  </li>
                ))}
                {unused.length > 12 && <li>and {unused.length - 12} more, marked "Nothing" in the list below</li>}
              </ul>
              <p className="muted">
                Up to {formatBytes(unusedSize)} is freed: images share parts, and a shared part stays. An image that a container starts to use meanwhile is kept, and so is one that a restore point of an app goes back to.
              </p>
            </Question>
          )}
          {search("Search images", images.length, shown.images.length)}
          {shown.images.length > 0 && images.length === 0 && none("images")}
          <div className="scroll" hidden={images.length === 0}>
            <table aria-label="Images">
              <thead>
                <tr>
                  <SortHeading sort={imageSort} name="Image" />
                  <SortHeading sort={imageSort} name="Size" />
                  <SortHeading sort={imageSort} name="Built" />
                  <th scope="col">Used by</th>
                </tr>
              </thead>
              <tbody>
                {images.map((image) => (
                  <tr key={image.id}>
                    <th scope="row" className="wrap">
                      {imageName(image)}
                    </th>
                    <td>{formatBytes(image.size)}</td>
                    <td>{image.created > 0 ? formatTime(image.created) : ""}</td>
                    <td className={(image.usedBy && image.usedBy.length > 0) || image.keptFor ? "wrap" : "muted"}>
                      {image.usedBy && image.usedBy.length > 0 ? usedBy(image.usedBy) : image.keptFor ? `Kept to undo an update of ${image.keptFor}` : "Nothing"}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </>
      )}
      {shown?.kind === "networks" && (
        <>
          <h4>Networks on {name}</h4>
          {search("Search networks", networks.length, shown.networks.length)}
          {shown.networks.length > 0 && networks.length === 0 && none("networks")}
          <div className="scroll" hidden={networks.length === 0}>
            <table aria-label="Networks">
              <thead>
                <tr>
                  <SortHeading sort={networkSort} name="Network" />
                  <SortHeading sort={networkSort} name="Type" />
                  <th scope="col">Addresses</th>
                  <th scope="col">Used by</th>
                </tr>
              </thead>
              <tbody>
                {networks.map((network) => (
                  <tr key={network.id}>
                    <th scope="row">{network.name}</th>
                    <td>
                      {network.driver}
                      {network.internal ? ", internal only" : ""}
                    </td>
                    <td className="wrap">{network.subnets?.join(", ")}</td>
                    <td className={network.usedBy && network.usedBy.length > 0 ? "wrap" : "muted"}>{usedBy(network.usedBy)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </>
      )}
      {shown?.kind === "volumes" && (
        <>
          <h4>Volumes on {name}</h4>
          {shown.volumes.length === 0 && <p className="muted">This server has no Docker volumes.</p>}
          {search("Search volumes", volumes.length, shown.volumes.length)}
          {shown.volumes.length > 0 && volumes.length === 0 && none("volumes")}
          {volumes.length > 0 && (
            <div className="scroll">
              <table aria-label="Volumes">
                <thead>
                  <tr>
                    <SortHeading sort={volumeSort} name="Volume" />
                    <SortHeading sort={volumeSort} name="Path on the server" />
                    <th scope="col">Used by</th>
                  </tr>
                </thead>
                <tbody>
                  {volumes.map((volume) => (
                    <tr key={volume.name}>
                      <th scope="row" className="wrap">
                        {volume.name}
                      </th>
                      <td className="wrap">{volume.mountpoint}</td>
                      <td className={volume.usedBy && volume.usedBy.length > 0 ? "wrap" : "muted"}>{usedBy(volume.usedBy)}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </>
      )}
      {shown && (
        <div className="row">
          <button type="button" onClick={() => setShown(undefined)}>
            Close
          </button>
        </div>
      )}
    </>
  );
}
