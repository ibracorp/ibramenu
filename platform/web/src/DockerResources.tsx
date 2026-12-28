import { useState } from "react";
import {
  checkImages,
  getDockerImages,
  getDockerNetworks,
  getDockerVolumes,
  updateProject,
  type DockerImage,
  type DockerNetwork,
  type DockerVolume,
  type HostJob,
  type ImageState,
} from "./api";
import { formatBytes, formatTime } from "./format";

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
  whyNot,
  busy,
  onStarted,
}: {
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
  const [loading, setLoading] = useState("");

  async function show(kind: Shown["kind"]) {
    setLoading(kind);
    setProblem("");
    setAsking("");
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
      {loading && <p role="status">{loading === "updates" ? "The server is asking the registries…" : "Asking the server…"}</p>}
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
              ? "This server has no containers, so there is nothing to compare."
              : updates.length === 0
                ? "No registry has a newer image for a container on this server."
                : `${updates.length === 1 ? "One image has" : `${updates.length} images have`} an update.`}{" "}
            The server asked the registries just now. Nothing was downloaded or changed.
          </p>
          {shown.images.length > 0 && (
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
                  {shown.images.map((image) => (
                    <tr key={`${image.image} ${image.containers.join(" ")}`}>
                      <th scope="row" className="wrap">
                        {image.image}
                      </th>
                      <td className={image.state === "update" ? "bad wrap" : image.state === "current" ? "good" : "wrap"}>
                        {image.state === "update"
                          ? "The registry has a newer image"
                          : image.state === "current"
                            ? "Up to date"
                            : `Not known. ${image.detail ?? ""}`}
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
              A container without a Compose project is not updated from here, because only its project's file says how
              to make it again.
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
                The server downloads exactly the images that the registries have now, and Compose makes the containers
                again that use them. They are away for a moment. Their volumes and folders are kept. If you changed the
                project's Compose file since those containers were made, those changes take effect too. If a registry has
                something else by then, nothing is changed.
              </p>
              <div className="row">
                <button type="button" onClick={() => void update(asking, forProject(asking))}>
                  Yes, update
                </button>
                <button type="button" onClick={() => setAsking("")}>
                  Not now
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
            {shown.images.length} images, {formatBytes(shown.images.reduce((sum, image) => sum + image.size, 0))} together
            before shared parts are counted once. The largest come first.
          </p>
          <div className="scroll">
            <table aria-label="Images">
              <thead>
                <tr>
                  <th scope="col">Image</th>
                  <th scope="col">Size</th>
                  <th scope="col">Built</th>
                  <th scope="col">Used by</th>
                </tr>
              </thead>
              <tbody>
                {shown.images.map((image) => (
                  <tr key={image.id}>
                    <th scope="row" className="wrap">
                      {image.tags && image.tags.length > 0 ? image.tags.join(", ") : `No name (${image.id.replace("sha256:", "").slice(0, 12)})`}
                    </th>
                    <td>{formatBytes(image.size)}</td>
                    <td>{image.created > 0 ? formatTime(image.created) : ""}</td>
                    <td className={image.usedBy && image.usedBy.length > 0 ? "wrap" : "muted"}>{usedBy(image.usedBy)}</td>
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
          <div className="scroll">
            <table aria-label="Networks">
              <thead>
                <tr>
                  <th scope="col">Network</th>
                  <th scope="col">Kind</th>
                  <th scope="col">Addresses</th>
                  <th scope="col">Used by</th>
                </tr>
              </thead>
              <tbody>
                {shown.networks.map((network) => (
                  <tr key={network.id}>
                    <th scope="row">{network.name}</th>
                    <td>
                      {network.driver}
                      {network.internal ? ", no way out" : ""}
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
          {shown.volumes.length > 0 && (
            <div className="scroll">
              <table aria-label="Volumes">
                <thead>
                  <tr>
                    <th scope="col">Volume</th>
                    <th scope="col">Where on the server</th>
                    <th scope="col">Used by</th>
                  </tr>
                </thead>
                <tbody>
                  {shown.volumes.map((volume) => (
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
            Close this list
          </button>
        </div>
      )}
    </>
  );
}
