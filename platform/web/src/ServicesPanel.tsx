import { useCallback, useEffect, useState } from "react";
import { useCan } from "./Role";
import { getServiceLog, getServices, restartService, type Service, type ServiceLog } from "./api";
import { HostJobList, useHostJobs } from "./HostJobs";
import { useRemembered } from "./remember";
import { SortHeading, useSort } from "./TableTools";

const logLines = 200;

/** Says what state a service is in, in words. */
function stateWords(service: Service): string {
  if (service.active === "failed") return "Failed";
  if (service.active === "active") return service.sub === "running" ? "Running" : `Active (${service.sub})`;
  if (service.active === "inactive") return "Stopped";
  return `${service.active} (${service.sub})`;
}

/** The services of one Linux server, and the log of one of them. */
export function ServicesPanel({ id, name, canManage: allowed }: { id: number; name: string; canManage: boolean }) {
  // What the server allows, and what the person may do.
  const can = useCan();
  const canManage = allowed && can.operate;
  const [services, setServices] = useState<Service[]>();
  const [problem, setProblem] = useState("");
  // What was typed and ticked is kept while the person looks at other pages.
  const [all, setAll] = useRemembered<boolean>(`all services ${id}`, false);
  const [filter, setFilter] = useRemembered<string>(`words services ${id}`, "");
  const sort = useSort<Service>(`services ${id}`, {
    Service: (service) => service.unit,
    State: (service) => `${service.active} ${service.sub}`,
    Description: (service) => service.description,
  });
  const [log, setLog] = useState<ServiceLog>();
  const [logProblem, setLogProblem] = useState("");
  const [reading, setReading] = useState("");
  /** The service that the person is asked about before it is restarted. */
  const [asking, setAsking] = useState("");
  const [restartProblem, setRestartProblem] = useState("");

  const load = useCallback(
    async (signal?: AbortSignal) => {
      try {
        const list = await getServices(id, signal);
        if (signal?.aborted) return;
        setServices(list);
        setProblem("");
      } catch (error) {
        if (!signal?.aborted) setProblem((error as Error).message);
      }
    },
    [id],
  );

  useEffect(() => {
    const controller = new AbortController();
    void load(controller.signal);
    return () => controller.abort();
  }, [load]);

  const { jobs, problem: jobsProblem, busy, started } = useHostJobs(id, () => void load());

  async function restart(unit: string) {
    setRestartProblem("");
    try {
      started(await restartService(id, unit));
      setAsking("");
    } catch (error) {
      setRestartProblem((error as Error).message);
    }
  }

  async function readLog(unit: string) {
    setReading(unit);
    setLogProblem("");
    try {
      setLog(await getServiceLog(id, unit, logLines));
    } catch (error) {
      setLog(undefined);
      setLogProblem((error as Error).message);
    } finally {
      setReading("");
    }
  }

  const failed = services?.filter((service) => service.active === "failed") ?? [];
  const running = services?.filter((service) => service.active === "active" && service.sub === "running") ?? [];
  const words = filter.trim().toLowerCase();
  const shown =
    services &&
    sort.sorted(
      services.filter(
        (service) =>
          (all || service.active === "failed" || (service.active === "active" && service.sub === "running")) &&
          (!words || service.unit.toLowerCase().includes(words) || service.description.toLowerCase().includes(words)),
      ),
    );

  return (
    <div className="confirm">
      <h3>Services on {name}</h3>
      {problem && (
        <p role="alert" className="bad">
          {problem}
        </p>
      )}
      {!services && !problem && <p role="status" className="working">Loading…</p>}
      {services && shown && (
        <>
          <p className={failed.length > 0 ? "bad" : "muted"}>
            {failed.length === 0
              ? `No failed services. ${running.length} running.`
              : `${failed.length} ${failed.length === 1 ? "service has" : "services have"} failed. ${running.length} running.`}
          </p>
          <div className="row">
            <label htmlFor={`service-filter-${id}`}>Filter</label>
            <input
              id={`service-filter-${id}`}
              className="short"
              value={filter}
              onChange={(event) => setFilter(event.target.value)}
              autoComplete="off"
              autoCapitalize="none"
              spellCheck={false}
            />
            <label>
              <input type="checkbox" checked={all} onChange={(event) => setAll(event.target.checked)} /> Also show stopped services
            </label>
            <button type="button" onClick={() => void load()}>
              Refresh
            </button>
          </div>
          <div className="scroll">
            <table>
              <thead>
                <tr>
                  <SortHeading sort={sort} name="Service" />
                  <SortHeading sort={sort} name="State" />
                  <SortHeading sort={sort} name="Description" />
                  <th scope="col">
                    <span className="hidden">Log{canManage ? " and restart" : ""}</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {shown.map((service) => (
                  <tr key={service.unit}>
                    <th scope="row">{service.unit.replace(/\.service$/, "")}</th>
                    <td className={service.active === "failed" ? "bad" : undefined}>{stateWords(service)}</td>
                    <td className="wrap">{service.description}</td>
                    <td>
                      <button
                        type="button"
                        aria-label={`Log of ${service.unit.replace(/\.service$/, "")}`}
                        aria-disabled={reading === service.unit}
                        onClick={() => void readLog(service.unit)}
                      >
                        Log
                      </button>
                      {canManage && (
                        <button
                          type="button"
                          aria-label={`Restart ${service.unit.replace(/\.service$/, "")}`}
                          aria-disabled={busy}
                          onClick={() => !busy && setAsking(service.unit)}
                        >
                          Restart
                        </button>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          {shown.length === 0 && <p className="muted">No services match.</p>}
        </>
      )}
      {asking && (
        <>
          <p>
            Restart {asking.replace(/\.service$/, "")} on {name}? It will be briefly unavailable.
          </p>
          <div className="row">
            <button type="button" onClick={() => void restart(asking)}>
              Yes, restart
            </button>
            <button type="button" onClick={() => setAsking("")}>
              Cancel
            </button>
          </div>
        </>
      )}
      {restartProblem && (
        <p role="alert" className="bad">
          {restartProblem}
        </p>
      )}
      <HostJobList jobs={jobs} problem={jobsProblem} />
      {logProblem && (
        <p role="alert" className="bad">
          {logProblem}
        </p>
      )}
      {log && (
        <>
          <h3>Log of {log.unit.replace(/\.service$/, "")}</h3>
          <p className="muted">
            {log.text
              ? `Last ${logLines} lines, oldest first${log.cut ? ". Earlier lines were cut" : ""}.`
              : "This service hasn't logged anything."}
          </p>
          {log.text && (
            <pre className="log" tabIndex={0} aria-label={`Log of ${log.unit}`}>
              {log.text}
            </pre>
          )}
          <div className="row">
            <button type="button" onClick={() => void readLog(log.unit)}>
              Refresh
            </button>
            <button type="button" onClick={() => setLog(undefined)}>
              Close log
            </button>
          </div>
        </>
      )}
    </div>
  );
}
