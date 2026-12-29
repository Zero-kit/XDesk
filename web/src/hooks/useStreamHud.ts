import { useMemo, useReducer, useRef, type SetStateAction } from "react";
import { useIsomorphicLayoutEffect } from "./useIsomorphicLayoutEffect";

type HudState = {
  hudCollapsed: boolean;
  showMetrics: boolean;
  metricsExpanded: boolean;
  touchBarOpen: boolean;
  pendingPowerAction: "restart" | "shutdown" | null;
  dragOverFile: boolean;
};

function initialHud(): HudState {
  return {
    hudCollapsed: false, showMetrics: false, metricsExpanded: false,
    touchBarOpen: typeof window !== "undefined" && !!window.matchMedia?.("(pointer: coarse)").matches,
    pendingPowerAction: null, dragOverFile: false,
  };
}

// Keep callbacks stable for the keyboard, pointer and signaling subscriptions.
export function useStreamHud() {
  const [state, dispatch] = useReducer(
    (current: HudState, change: (state: HudState) => Partial<HudState>) => {
      const patch = change(current);
      return (Object.keys(patch) as (keyof HudState)[]).some(key => patch[key] !== current[key])
        ? { ...current, ...patch } : current;
    }, undefined, initialHud,
  );
  const showMetricsRef = useRef(state.showMetrics);
  useIsomorphicLayoutEffect(() => { showMetricsRef.current = state.showMetrics; }, [state.showMetrics]);

  const actions = useMemo(() => {
    const toggle = (key: "hudCollapsed" | "showMetrics" | "metricsExpanded" | "touchBarOpen") =>
      (value: SetStateAction<boolean>) => dispatch(current => ({
        [key]: typeof value === "function" ? value(current[key]) : value,
      }));
    return {
      setHudCollapsed: toggle("hudCollapsed"),
      setShowMetrics: toggle("showMetrics"),
      setMetricsExpanded: toggle("metricsExpanded"),
      setTouchBarOpen: toggle("touchBarOpen"),
      setPendingPowerAction: (pendingPowerAction: HudState["pendingPowerAction"]) => dispatch(() => ({ pendingPowerAction })),
      setDragOverFile: (dragOverFile: boolean) => dispatch(() => ({ dragOverFile })),
      resetInteraction: (viewOnly = false) => dispatch(() => ({
        pendingPowerAction: null, dragOverFile: false, ...(viewOnly && { touchBarOpen: false }),
      })),
    };
  }, []);
  return { ...state, ...actions, showMetricsRef };
}
