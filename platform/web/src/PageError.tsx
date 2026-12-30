import { Component, type ReactNode } from "react";

interface Props {
  children: ReactNode;
}

/**
 * Stands in for a page that ran into an error it did not expect, so that
 * the menu and the other pages keep working. Give it the page as its key:
 * moving to another page starts afresh.
 */
export class PageError extends Component<Props, { error?: Error }> {
  state: { error?: Error } = {};

  static getDerivedStateFromError(error: Error) {
    return { error };
  }

  componentDidCatch(error: Error) {
    // For the browser's console, where a report of the problem can copy it from.
    console.error(error);
  }

  render() {
    if (!this.state.error) return this.props.children;
    return (
      <section>
        <h1>Something went wrong</h1>
        <p role="alert" className="bad">
          This page ran into an unexpected error. Your servers are not affected.
        </p>
        <p className="muted">
          Reload the page to try again. If it keeps happening, please report it with these details:{" "}
          <code>{this.state.error.message || String(this.state.error)}</code>
        </p>
        <button type="button" onClick={() => window.location.reload()}>
          Reload
        </button>
      </section>
    );
  }
}
