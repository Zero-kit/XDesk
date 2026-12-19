interface XDeskLogoProps {
  className?: string;
}

/** Shared XDesk brand mark backed by the single client/src-tauri/icons/icon.png source (synced to /favicon.png). */
export function XDeskLogo({ className = "w-7 h-7" }: XDeskLogoProps) {
  return (
    <img
      src="/favicon.png"
      alt=""
      aria-hidden="true"
      draggable={false}
      className={className}
    />
  );
}
