import { mutate } from "swr";

export const PANEL_SESSION_KEY = "/v1/panel/auth/session";
export const ACCOUNT_SESSION_KEY = "/v1/account/me";
/** The customer overview, preloaded alongside the session. */
export const ACCOUNT_OVERVIEW_KEY = "/v1/account/overview";

/**
 * Forgets what was cached before a sign-in, to be called between the sign-in
 * succeeding and the navigation into the panel.
 *
 * A session that expired in an open tab leaves its 401 in SWR's cache, and the
 * cache outlives the client-side trip to the sign-in screen. Without this the
 * shell's first render after signing in reads that old 401 and sends the person
 * straight back, although the new session is valid; only a second sign-in, by
 * then with a good answer cached, got through.
 *
 * `undefined` is passed explicitly: it is what clears the entry, where
 * `mutate(key)` alone would only revalidate and keep the error. Revalidation is
 * left on because it also drops the in-flight and preloaded requests, so an
 * automatic sign-in within the deduplication window is not handed the old 401.
 */
export async function forgetPanelSession(): Promise<void> {
  await mutate(PANEL_SESSION_KEY, undefined);
}

/** The customer panel's half of `forgetPanelSession`. */
export async function forgetAccountSession(): Promise<void> {
  await Promise.all([
    mutate(ACCOUNT_SESSION_KEY, undefined),
    mutate(ACCOUNT_OVERVIEW_KEY, undefined),
  ]);
}
