import { tr } from "../../i18n/index.ts";
import { RefObject } from "react";
import { useIsomorphicLayoutEffect } from "../../hooks/useIsomorphicLayoutEffect";
import { Monitor, RefreshCw } from "lucide-react";
import { Button, InlineFeedback } from "../ui";
import { ConnState } from "../../hooks/useStreamConnection";
import type { StageCursor } from "../../hooks/useCursorOverlay";
import { MAX_TRANSFER_FILE_MB } from "../../lib/product";
import { ViewportTransform } from "../../lib/touchMath";

interface StreamStageOverlayProps {
  deviceName: string;
  connState: ConnState;
  connStage: string;
  waitingForInput: boolean;
  viewOnly: boolean;
  connError: string;
  recoveryHint?: string;
  dragOverFile: boolean;
  transportMode: "p2p" | "ws-relay";
  videoRotation: number;
  audioOn: boolean;
  viewport?: ViewportTransform;
  stageCursor?: StageCursor;
  videoRef: RefObject<HTMLVideoElement>;
  canvasRef: RefObject<HTMLCanvasElement>;
  canvasKey?: number;
  recovering: boolean;
  onRetry?: () => void;
  onDisconnect: () => void;
}

export function StreamStageOverlay({
  deviceName,
  connState,
  connStage,
  waitingForInput,
  viewOnly,
  connError,
  recoveryHint,
  dragOverFile,
  transportMode,
  videoRotation,
  audioOn,
  viewport,
  stageCursor,
  videoRef,
  canvasRef,
  canvasKey,
  recovering,
  onRetry,
  onDisconnect,
}: StreamStageOverlayProps) {
  const rotatedStyle =
    videoRotation === 90 || videoRotation === 270
      ? {
          width: "100dvh",
          height: "100vw",
          left: "50%",
          top: "50%",
          transform: `translate(-50%, -50%) rotate(${videoRotation}deg)`,
        }
      : videoRotation === 180
        ? { transform: "rotate(180deg)" }
        : undefined;

  const mediaClassName =
    videoRotation === 90 || videoRotation === 270
      ? "absolute object-contain bg-stream-background pointer-events-none select-none"
      : "absolute inset-0 w-full h-full object-contain bg-stream-background pointer-events-none select-none";

  const reposition = stageCursor?.visible && connState === "connected" ? stageCursor.reposition : undefined;
  useIsomorphicLayoutEffect(() => {
    if (!reposition) return;
    const media = transportMode === "p2p" ? videoRef.current : canvasRef.current;
    if (!media) return;
    const observer = new ResizeObserver(reposition);
    observer.observe(media);
    media.addEventListener("resize", reposition);
    const attributes = transportMode === "ws-relay" ? new MutationObserver(reposition) : undefined;
    attributes?.observe(media, { attributeFilter: ["width", "height"] });
    return () => {
      observer.disconnect();
      media.removeEventListener("resize", reposition);
      attributes?.disconnect();
    };
  }, [reposition, videoRef, canvasRef, canvasKey, transportMode]);
  useIsomorphicLayoutEffect(() => { reposition?.(); }, [viewport?.scale, videoRotation, transportMode, reposition]);

  const zoomed = viewport && viewport.scale > 1.001;
  const viewportStyle = zoomed
    ? {
        transform: `translate3d(${viewport.tx}px, ${viewport.ty}px, 0) scale(${viewport.scale})`,
        transformOrigin: "0 0",
        willChange: "transform" as const,
      }
    : undefined;

  return (
    <>
      {dragOverFile && connState === "connected" && (
        <div className="absolute inset-0 z-40 bg-black/50 backdrop-blur-sm flex items-center justify-center pointer-events-none animate-backdrop-enter">
          <div className="px-6 py-4 rounded-xl bg-hud-surface/95 border border-hud-border shadow-lg text-center animate-modal-enter">
            <div className="text-[15px] font-semibold text-hud-text">
              {tr("dropFilesHint")}
            </div>
            <p className="text-[12px] text-hud-muted mt-1">
              {tr("dropLocation", MAX_TRANSFER_FILE_MB)}
            </p>
          </div>
        </div>
      )}

      <div style={viewportStyle} className="absolute inset-0 pointer-events-none select-none">
        <canvas key={canvasKey} ref={canvasRef} style={rotatedStyle}
          className={`${mediaClassName} ${transportMode === "ws-relay" ? "" : "opacity-0"}`} />
        <video
          ref={videoRef}
          autoPlay
          playsInline
          muted={transportMode === "ws-relay" || !audioOn}
          style={rotatedStyle}
          className={`${mediaClassName} ${transportMode === "ws-relay" ? "opacity-0" : ""}`}
        />

        {connState === "connected" && stageCursor?.visible && (
          <div
            ref={stageCursor.element}
            data-remote-cursor={stageCursor.remote || undefined}
            aria-hidden
            className="absolute left-0 top-0 z-20 origin-top-left pointer-events-none select-none"
          >
            {stageCursor.dragging && (
              <span className="absolute -left-2.5 -top-2.5 w-5 h-5 rounded-full border-2 border-online/80 bg-online/15" />
            )}
            {stageCursor.sprite ? (
              <img src={stageCursor.sprite.src} alt="" draggable={false}
                style={{ transform: `translate(-${stageCursor.sprite.hotX}px, -${stageCursor.sprite.hotY}px)` }} />
            ) : (
              <svg
                width="20"
                height="20"
                viewBox="0 0 20 20"
                fill="none"
                className="drop-shadow-[0_1px_2px_rgba(0,0,0,0.75)]"
              >
                <path
                  d="M2.5 1.5L16.5 10.2L10.3 11.4L7.2 17.5L2.5 1.5Z"
                  fill="#FFFFFF"
                  stroke="#09090B"
                  strokeWidth="1.4"
                  strokeLinejoin="round"
                />
              </svg>
            )}
          </div>
        )}
      </div>

      {((recovering && connState === "connected") || (waitingForInput && connState === "connecting")) && (
        <span role="status" className="pointer-events-none absolute left-1/2 top-12 w-max max-w-[90vw] -translate-x-1/2 rounded-md border border-hud-border bg-hud-surface px-3 py-1.5 text-xs text-hud-text">
          {tr(connState === "connecting" ? "streamInputPending" : "recoveringVideo")}
        </span>
      )}
      {connState === "connected" && !recovering && (
        <span role="status" className="sr-only">{tr(viewOnly ? "streamViewReady" : "streamInputReady")}</span>
      )}
      {(connState === "error" || (connState === "connecting" && !waitingForInput)) && (
        <div
          className="dark absolute inset-0 z-10 flex items-center justify-center bg-stream-background p-6 cursor-default"
          onClick={(e) => e.stopPropagation()}
        >
          <div className="max-w-sm w-full max-h-full overflow-y-auto bg-hud-surface border border-hud-border rounded-xl p-6 text-center text-hud-text flex flex-col items-center gap-4 shadow-sm">
            <div className="w-10 h-10 rounded-full bg-white/5 border border-hud-border flex items-center justify-center">
              <Monitor className={`w-5 h-5 ${connState === "error" ? "text-hud-danger" : "text-online animate-pulse"}`} />
            </div>
            <div className="max-w-full [overflow-wrap:anywhere] flex flex-col gap-1">
              <div className="text-[15px] font-semibold text-hud-text">
                {connState === "connecting" ? tr("connectingTo", deviceName) : tr("notConnected")}
              </div>
              <InlineFeedback tone={connState === "error" ? "error" : "info"} className="text-[13px]">
                {connState === "connecting" ? connStage : connError || tr("connectionFailed")}
              </InlineFeedback>
              {connState === "error" && recoveryHint && (
                <p className="text-xs text-hud-muted">{recoveryHint}</p>
              )}
            </div>
            <div className="flex flex-wrap justify-center items-center gap-2">
              {connState === "error" && onRetry && (
                <Button variant="primary" size="md" onClick={onRetry}>
                  <RefreshCw className="w-3.5 h-3.5" />
                  {tr("retryConnection")}
                </Button>
              )}
              <Button variant="secondary" size="md" onClick={onDisconnect}>
                {tr("backToDevices")}
              </Button>
            </div>
          </div>
        </div>
      )}
    </>
  );
}
