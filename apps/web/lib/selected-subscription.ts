"use client";

import { useCallback, useState } from "react";

const KEY = "omniflow.account.subscription";

function remembered(): string | null {
  try {
    return typeof window === "undefined" ? null : window.sessionStorage.getItem(KEY);
  } catch {
    // Storage can be refused outright (a locked-down webview); the first
    // subscription is a fine answer then.
    return null;
  }
}

/**
 * Which of several subscriptions the customer is looking at.
 *
 * Kept for the browser session rather than in one screen's state: the
 * dashboard's devices tile leads to the devices screen, which has to open on
 * the same subscription, and coming back must not jump to the first one. A
 * remembered id that no longer exists is the caller's to ignore.
 */
export function useSelectedSubscription(): [string | null, (id: string) => void] {
  const [selected, setSelected] = useState<string | null>(remembered);
  const select = useCallback((id: string) => {
    setSelected(id);
    try {
      window.sessionStorage.setItem(KEY, id);
    } catch {
      // Not remembered, still selected.
    }
  }, []);
  return [selected, select];
}
