import { useId } from "react";

interface XDeskLogoProps {
  className?: string;
}

/** Shared XDesk brand mark matching the native app/tray icon. */
export function XDeskLogo({ className = "w-7 h-7" }: XDeskLogoProps) {
  const gradId = useId();
  return (
    <svg
      viewBox="0 0 128 128"
      fill="none"
      xmlns="http://www.w3.org/2000/svg"
      className={className}
      aria-hidden="true"
    >
      <defs>
        <linearGradient id={gradId} x1="64" y1="6" x2="64" y2="122" gradientUnits="userSpaceOnUse">
          <stop offset="0%" stopColor="#27272A" />
          <stop offset="100%" stopColor="#09090B" />
        </linearGradient>
      </defs>
      <rect x="4" y="4" width="120" height="120" rx="28" fill={`url(#${gradId})`} />
      <rect
        x="5"
        y="5"
        width="118"
        height="118"
        rx="27"
        stroke="#FFFFFF"
        strokeOpacity="0.16"
        strokeWidth="2"
      />
      <rect
        x="26"
        y="26"
        width="76"
        height="76"
        rx="14"
        stroke="#FFFFFF"
        strokeOpacity="0.14"
        strokeWidth="3"
      />
      <path
        d="M41 41L87 87"
        stroke="#FAFAFA"
        strokeWidth="11"
        strokeLinecap="round"
      />
      <path
        d="M41 87L78 50"
        stroke="#FAFAFA"
        strokeWidth="11"
        strokeLinecap="round"
      />
      <circle cx="87" cy="41" r="9.5" fill="#10B981" fillOpacity="0.32" />
      <circle cx="87" cy="41" r="6" fill="#10B981" />
    </svg>
  );
}
