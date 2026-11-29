/**
 * Adopting the browser's time zone for an account that never chose one.
 *
 * Every account starts on UTC, and Telegram tells neither the bot nor the
 * Mini App where its user is. The browser does know — the device's own zone,
 * which a VPN does not change — so the panel stores it the first time it sees
 * an account still on UTC. The bot then writes dates and counts quiet hours in
 * that zone. A zone the customer picked themselves is never replaced: only UTC
 * is, and UTC is indistinguishable from "never chosen".
 */

const UNSET = new Set(["", "UTC", "Etc/UTC"]);

/** The zone to store, or null when there is nothing to adopt. */
export function zoneToAdopt(
  stored: string | undefined,
  detected: string | undefined,
): string | null {
  if (!UNSET.has(stored ?? "") || !detected || UNSET.has(detected)) {
    return null;
  }
  try {
    new Intl.DateTimeFormat("en", { timeZone: detected });
  } catch {
    return null;
  }
  return detected;
}

/** The browser's zone, or "" where `Intl` cannot say. */
export function detectedTimeZone(): string {
  try {
    return Intl.DateTimeFormat().resolvedOptions().timeZone ?? "";
  } catch {
    return "";
  }
}
