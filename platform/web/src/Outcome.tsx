import { useCallback, useState } from "react";

/**
 * How something that was asked for is going, or how it ended.
 *
 * Every button that changes something says so with <Outcome>, right beside itself: the person is
 * looking at the button they pressed, not at a table at the foot of the page.
 */
export type OutcomeState =
  | { state: "working"; text: string }
  | { state: "done"; text: string }
  | {
      state: "failed";
      text: string;
      /** What the server or the program printed, shown behind "Show output". */
      output?: string;
    };

/** The three lines of one action: "Restarting proxy…", "Restarted proxy", "Couldn't restart proxy". */
export interface OutcomeWords {
  working: string;
  done: string;
  /** Without a full stop: the reason is put after it. */
  failed: string;
}

interface OutcomeProps {
  outcome?: OutcomeState;
  /**
   * Takes the line away. Give it wherever the line would otherwise stay for good: a finished
   * line is kept until the person dismisses it or does the next thing.
   */
  onClose?: () => void;
}

/**
 * The short line beside a button that says what came of pressing it.
 * It is read out by a screen reader: "working" and "done" politely, a failure at once.
 */
export function Outcome({ outcome, onClose }: OutcomeProps) {
  if (!outcome) return null;
  if (outcome.state === "working") {
    return (
      <p role="status" className="outcome working">
        {outcome.text}
      </p>
    );
  }
  const close = onClose && (
    <button type="button" className="quiet close" aria-label="Dismiss" title="Dismiss" onClick={onClose}>
      <span aria-hidden="true">×</span>
    </button>
  );
  if (outcome.state === "done") {
    return (
      <div className="outcome done">
        <p role="status">{outcome.text}</p>
        {close}
      </div>
    );
  }
  return (
    <div className="outcome failed">
      <p role="alert">{outcome.text}</p>
      {close}
      {outcome.output && (
        <details>
          <summary>Show output</summary>
          <pre>{outcome.output}</pre>
        </details>
      )}
    </div>
  );
}

/** Puts the reason after "Couldn't …", unless there is none. */
export function because(failed: string, reason?: string): string {
  const why = reason?.trim();
  return why ? `${failed}: ${why}` : `${failed}.`;
}

/**
 * The outcome of a job that the server runs and the page follows, such as a guest action or a
 * change on a Linux server. A state that is none of the known ones means nobody knows how it ended.
 */
export function outcomeOf(job: { state: string; detail?: string; output?: string }, words: OutcomeWords): OutcomeState {
  switch (job.state) {
    case "queued":
    case "running":
      return { state: "working", text: words.working };
    case "ok":
      return { state: "done", text: words.done };
    case "failed":
      return { state: "failed", text: because(words.failed, job.detail), output: job.output };
    default:
      return {
        state: "failed",
        text: `IBRAMENU couldn't find out how this ended. ${job.detail ?? ""}`.trim(),
        output: job.output,
      };
  }
}

/**
 * The outcome of one button, for an action that is over when its request is answered.
 *
 *   const saved = useOutcome();
 *   <button onClick={() => void saved.run(words, () => saveIt())}>Save</button>
 *   {saved.line}
 *
 * For a job that is followed over time, keep the job and show <Outcome outcome={outcomeOf(job, words)} />.
 */
export function useOutcome() {
  const [outcome, setOutcome] = useState<OutcomeState>();
  const clear = useCallback(() => setOutcome(undefined), []);
  /** Runs the action and says how it went. Answers whether it worked. */
  const run = useCallback(async (words: OutcomeWords, action: () => Promise<unknown>): Promise<boolean> => {
    setOutcome({ state: "working", text: words.working });
    try {
      await action();
      setOutcome({ state: "done", text: words.done });
      return true;
    } catch (error) {
      setOutcome({ state: "failed", text: because(words.failed, (error as Error).message) });
      return false;
    }
  }, []);
  return {
    outcome,
    set: setOutcome,
    clear,
    run,
    busy: outcome?.state === "working",
    /** The line itself, to put beside the button. */
    line: <Outcome outcome={outcome} onClose={clear} />,
  };
}
