import type { Bundle, CatalogueApp } from "./api";
import { formatBytes } from "./format";

/**
 * Says why an app can't be installed together with others, or nothing if it
 * can. allowed is the special access that the server allows apps: a new
 * server allows none.
 */
export function whyNotInSet(app: CatalogueApp, allowed: string[] = []): string | undefined {
  if (app.inputs.some((input) => input.required)) return "needs settings";
  const missing = app.access.filter((access) => !allowed.includes(access.type) && !allowed.includes(`${access.type}:${access.value ?? ""}`));
  if (missing.length > 0) return "needs access";
  return undefined;
}

/** The memory that these apps recommend together, in words, or nothing if none says. */
export function memoryWords(apps: CatalogueApp[]): string | undefined {
  const total = apps.reduce((sum, app) => sum + (app.memoryMb ?? 0), 0);
  return total > 0 ? formatBytes(total * 2 ** 20) : undefined;
}

interface Props {
  /** Names the tick boxes, so that two pickers on one page stay apart. */
  name: string;
  catalogue: CatalogueApp[];
  bundles: Bundle[];
  chosen: string[];
  onChange: (chosen: string[]) => void;
  /** Says why an app can't be chosen here, or nothing if it can. */
  blocked: (app: CatalogueApp) => string | undefined;
  /** Keeps the list of single apps closed until asked for, where the page is short. */
  folded?: boolean;
}

/** Bundles to choose in one go, and a tick box for every app. */
export function AppPicker({ name, catalogue, bundles, chosen, onChange, blocked, folded }: Props) {
  const free = new Set(catalogue.filter((app) => !blocked(app)).map((app) => app.id));
  const inBundle = (bundle: Bundle) => bundle.apps.filter((id) => free.has(id));
  const offered = bundles.filter((bundle) => inBundle(bundle).length > 0);
  const whole = (bundle: Bundle) => inBundle(bundle).every((id) => chosen.includes(id));
  const toggleBundle = (bundle: Bundle) => {
    const apps = inBundle(bundle);
    onChange(whole(bundle) ? chosen.filter((id) => !apps.includes(id)) : [...chosen, ...apps.filter((id) => !chosen.includes(id))]);
  };

  const list = (
    <ul className="pick" aria-label="Apps">
      {catalogue.map((app) => {
        const why = blocked(app);
        return (
          <li key={app.id}>
            <label className={why ? "muted" : undefined} title={app.summary}>
              <input
                type="checkbox"
                name={`${name}-${app.id}`}
                disabled={Boolean(why)}
                checked={!why && chosen.includes(app.id)}
                onChange={(event) => onChange(event.target.checked ? [...chosen, app.id] : chosen.filter((id) => id !== app.id))}
              />{" "}
              {app.name}
              {why && <small> · {why}</small>}
            </label>
          </li>
        );
      })}
    </ul>
  );

  return (
    <div className="app-picker">
      {offered.length > 0 && (
        <div className="bundles" role="group" aria-label="Bundles">
          {offered.map((bundle) => (
            <button
              key={bundle.id}
              type="button"
              aria-pressed={whole(bundle)}
              title={bundle.summary}
              onClick={() => toggleBundle(bundle)}
            >
              <strong>{bundle.name}</strong>
              <span className="muted">
                {inBundle(bundle)
                  .map((id) => catalogue.find((app) => app.id === id)?.name)
                  .join(", ")}
              </span>
            </button>
          ))}
        </div>
      )}
      {folded ? (
        <details className="more">
          <summary>All apps</summary>
          {list}
        </details>
      ) : (
        list
      )}
    </div>
  );
}
