/**
 * ErrorBoundary — M5. The SPA had no boundary at all, so a throw in any page
 * unmounted the whole tree to a blank document — the white-screen failure the
 * ux.md §5 error states exist to prevent. One boundary around the routed
 * content keeps the shell (and the live socket) alive and names what broke.
 */

import { Component, type ErrorInfo, type ReactNode } from 'react';

interface Props {
  children: ReactNode;
  /** Change it to remount the subtree — the route, for the shell's boundary. */
  resetKey?: string;
}

interface State {
  error: Error | null;
}

export class ErrorBoundary extends Component<Props, State> {
  state: State = { error: null };

  static getDerivedStateFromError(error: Error): State {
    return { error };
  }

  componentDidCatch(error: Error, info: ErrorInfo): void {
    // The console keeps the stack; the UI shows the short version.
    console.error('[cmxweb] render error:', error, info.componentStack);
  }

  componentDidUpdate(prev: Props): void {
    if (prev.resetKey !== this.props.resetKey && this.state.error) this.setState({ error: null });
  }

  render(): ReactNode {
    const { error } = this.state;
    if (error) {
      return (
        <div className="error-panel" role="alert">
          <div>This panel failed to render.</div>
          <span className="code">{error.message}</span>
          <button className="btn btn-sm" style={{ marginTop: 8 }} onClick={() => this.setState({ error: null })}>
            Try again
          </button>
        </div>
      );
    }
    return this.props.children;
  }
}
