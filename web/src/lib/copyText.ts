export async function copyText(value: string): Promise<void> {
  if (navigator.clipboard?.writeText) {
    try {
      await navigator.clipboard.writeText(value);
      return;
    } catch {
      // Some embedded WebViews expose Clipboard but reject writes.
    }
  }

  // Self-hosted HTTP pages may not expose the Clipboard API.
  const previous = document.activeElement;
  const input = document.createElement("textarea");
  input.value = value;
  input.className = "fixed top-0 left-0 opacity-0 pointer-events-none";
  input.readOnly = true;
  const container = previous?.closest('[role="dialog"]') ?? document.fullscreenElement ?? document.body;
  container.appendChild(input);
  try {
    input.select();
    if (!document.execCommand("copy")) throw new Error("copy failed");
  } finally {
    input.remove();
    if (previous instanceof HTMLElement) previous.focus({ preventScroll: true });
  }
}
