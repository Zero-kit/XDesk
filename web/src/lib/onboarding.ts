import { accountPreferenceFields, accountSyncActive, updateAccountSync } from "./accountSync.ts";

const onboardingKey = "xdesk-onboarding-complete";
export const streamHintKey = "xdesk-stream-hint-seen";

export function needsOnboarding() {
  if (accountSyncActive()) return accountPreferenceFields().onboarding_completed !== true;
  try { return localStorage.getItem(onboardingKey) !== "1"; }
  catch { return false; }
}

export function completeOnboarding() {
  if (accountSyncActive()) {
    updateAccountSync({ onboarding_completed: true });
    return;
  }
  try { localStorage.setItem(onboardingKey, "1"); }
  catch { /* A browser storage policy must never block navigation. */ }
}
