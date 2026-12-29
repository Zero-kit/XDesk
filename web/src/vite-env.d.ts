/// <reference types="vite/client" />

declare const __XDESK_BUILD_TIME__: string;

declare const __XDESK_REVISION__: string;

interface Window {
  readonly __XDESK_NATIVE_BUILD_ID__?: string | null;
  readonly __XDESK_SERVER_APPROVAL__?: Readonly<{ server: string; fingerprint: string | null }>;
}
