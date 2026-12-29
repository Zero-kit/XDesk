import { Component, Suspense, type ReactNode } from "react";
import { tr } from "../i18n";
import { Button } from "./ui";

// A rolling deployment can invalidate the chunk referenced by an open tab.
// Leave navigation available and let the user decide when to reload.
export class PageBoundary extends Component<{ children: ReactNode; fallback?: ReactNode }> {
  state = { failed: false };

  static getDerivedStateFromError() {
    return { failed: true };
  }

  render() {
    if (this.state.failed) {
      return (
        <div role="alert" className="grid justify-items-center gap-4 py-12 text-sm">
          <p>{tr("pageLoadFailed")}</p>
          <div className="flex flex-wrap justify-center gap-2">
            <Button variant="primary" onClick={() => this.setState({ failed: false })}>{tr("retry")}</Button>
            <Button onClick={() => window.location.reload()}>{tr("reloadPage")}</Button>
          </div>
        </div>
      );
    }
    const fallback = this.props.fallback ?? (
      <p role="status" className="secondary-text py-12 text-center">{tr("loadingPage")}</p>
    );
    return <Suspense fallback={fallback}>{this.props.children}</Suspense>;
  }
}
