/**
 * The customer panel's bridge to Telegram, through tma.js (@tma.js/sdk).
 *
 * Everything here is a no-op outside a Telegram Mini App, and every call is
 * guarded: a client too old for a feature, or a method Telegram refuses,
 * leaves the panel as it was — a working web page. The SDK talks to Telegram
 * the way Telegram's own script does (`TelegramWebviewProxy` in the apps,
 * `postMessage` to Telegram Web when framed) and loads nothing from outside,
 * so the panel's CSP needs no change for it.
 */
import {
  addToHomeScreen,
  backButton,
  checkHomeScreenStatus,
  downloadFile,
  hapticFeedback,
  type InvoiceStatus,
  init,
  invoice,
  isTMA,
  miniApp,
  on,
  openLink,
  openTelegramLink,
  retrieveRawInitData,
  settingsButton,
  shareURL,
  swipeBehavior,
  viewport,
} from "@tma.js/sdk";

let started = false;

/** Runs a Telegram call, swallowing what an old or refusing client throws. */
function attempt(call: () => void) {
  try {
    call();
  } catch {
    // An unsupported method or a client that refused it: nothing to do.
  }
}

/**
 * Whether this page was opened by Telegram as a Mini App. tma.js reads the
 * launch parameters from the URL and keeps them for the tab, so the answer
 * holds after the first navigation drops the fragment.
 */
export function inTelegram(): boolean {
  if (typeof window === "undefined") {
    return false;
  }
  try {
    return isTMA();
  } catch {
    return false;
  }
}

/**
 * Starts the SDK and prepares the Mini App: ready, expanded, the viewport's
 * safe areas as CSS variables (`--tg-viewport-*`), and vertical swipes off so
 * scrolling a long page cannot close the panel. Returns false outside
 * Telegram. Safe to call more than once.
 */
export function startTelegram(): boolean {
  if (started) {
    return true;
  }
  if (!inTelegram()) {
    return false;
  }
  try {
    init();
  } catch {
    return false;
  }
  started = true;
  attempt(() => miniApp.mount());
  attempt(() => miniApp.ready());
  attempt(() => {
    if (swipeBehavior.isSupported()) {
      swipeBehavior.mount();
      swipeBehavior.disableVertical();
    }
  });
  attempt(() => {
    if (backButton.isSupported()) {
      backButton.mount();
    }
  });
  attempt(() => {
    if (settingsButton.isSupported()) {
      settingsButton.mount();
    }
  });
  attempt(() => {
    viewport
      .mount()
      .then(() => {
        attempt(() => viewport.expand());
        attempt(() => {
          if (!viewport.isCssVarsBound()) {
            viewport.bindCssVars();
          }
        });
      })
      .catch(() => undefined);
  });
  return true;
}

/** Asks Telegram for full screen, where the client supports it. */
export function requestTelegramFullscreen() {
  if (!started) {
    return;
  }
  attempt(() => {
    if (viewport.requestFullscreen.isAvailable()) {
      viewport.requestFullscreen().catch(() => undefined);
    }
  });
}

/**
 * The raw launch data Telegram signed for this Mini App, for the sign-in
 * request; tma.js keeps it for the tab, so it is there after navigation too.
 */
export function telegramInitData(): string | undefined {
  try {
    const raw = retrieveRawInitData();
    return raw && raw.length > 0 ? raw : undefined;
  } catch {
    return undefined;
  }
}

/** sessionStorage key naming the launch whose start argument was acted on. */
const LAUNCH_TAKEN = "omniflow.launch";

/**
 * The `startapp` argument of the link that opened this Mini App, once per
 * launch: a reload or a return to the first screen must not send the customer
 * back to where the link led. Null when there is none or it was taken.
 *
 * It is read from the page's copy of the launch data and is only a hint about
 * where to go; what it may be worth is decided by the API.
 */
export function takeTelegramStartParam(): string | null {
  const raw = telegramInitData();
  if (!raw) {
    return null;
  }
  const data = new URLSearchParams(raw);
  const argument = data.get("start_param");
  if (!argument) {
    return null;
  }
  const launch = data.get("hash") ?? argument;
  try {
    if (window.sessionStorage.getItem(LAUNCH_TAKEN) === launch) {
      return null;
    }
    window.sessionStorage.setItem(LAUNCH_TAKEN, launch);
  } catch {
    // Without storage there is no telling a reload from a launch, and being
    // sent away on every reload is worse than a link that opens the front page.
    return null;
  }
  return argument;
}

/** Haptic feedback, where Telegram offers it; silent everywhere else. */
export const haptic = {
  /** A tap on a control. */
  tap(style: "light" | "medium" | "heavy" | "rigid" | "soft" = "light") {
    if (started) {
      attempt(() => hapticFeedback.isSupported() && hapticFeedback.impactOccurred(style));
    }
  },
  /** A choice changed: a tab, a switch, an option. */
  selection() {
    if (started) {
      attempt(() => hapticFeedback.isSupported() && hapticFeedback.selectionChanged());
    }
  },
  /** An outcome: something succeeded, failed, or needs attention. */
  notify(type: "success" | "error" | "warning") {
    if (started) {
      attempt(() => hapticFeedback.isSupported() && hapticFeedback.notificationOccurred(type));
    }
  },
};

/**
 * Shows Telegram's own back button and routes its press to `onBack`, or hides
 * it when `onBack` is null. Returns the unsubscribe for the press.
 */
export function setTelegramBackButton(onBack: (() => void) | null): () => void {
  if (!started) {
    return () => undefined;
  }
  let off: () => void = () => undefined;
  attempt(() => {
    if (!backButton.isMounted()) {
      return;
    }
    if (onBack) {
      backButton.show();
      off = backButton.onClick(onBack);
    } else {
      backButton.hide();
    }
  });
  return off;
}

/**
 * Shows "Settings" in Telegram's own menu for the Mini App and routes its
 * press to `onPress`. Returns what hides it again.
 */
export function setTelegramSettingsButton(onPress: () => void): () => void {
  if (!started) {
    return () => undefined;
  }
  let off: () => void = () => undefined;
  attempt(() => {
    if (settingsButton.isMounted()) {
      settingsButton.show();
      off = settingsButton.onClick(onPress);
    }
  });
  return () => {
    off();
    attempt(() => {
      if (settingsButton.isMounted()) {
        settingsButton.hide();
      }
    });
  };
}

/**
 * Paints Telegram's header, background and bottom bar in the panel's own
 * background colour, so the Mini App reads as one surface. Takes a
 * `#rrggbb` colour.
 */
export function setTelegramChromeColor(color: string) {
  if (!started || !/^#[0-9a-f]{6}$/i.test(color)) {
    return;
  }
  attempt(
    () => miniApp.setHeaderColor.isAvailable() && miniApp.setHeaderColor(color as `#${string}`),
  );
  attempt(() => miniApp.setBgColor.isAvailable() && miniApp.setBgColor(color as `#${string}`));
  attempt(
    () =>
      miniApp.setBottomBarColor.isAvailable() && miniApp.setBottomBarColor(color as `#${string}`),
  );
}

/**
 * Opens a link the way a Mini App should: a t.me link inside Telegram, any
 * other web link in Telegram's browser rather than in place of the panel.
 * Returns false when it did not handle the link.
 */
export function openThroughTelegram(href: string): boolean {
  if (!started) {
    return false;
  }
  let url: URL;
  try {
    url = new URL(href, window.location.href);
  } catch {
    return false;
  }
  if (url.origin === window.location.origin) {
    return false;
  }
  if (url.protocol === "https:" && url.hostname === "t.me") {
    let opened = false;
    attempt(() => {
      openTelegramLink(url.toString());
      opened = true;
    });
    return opened;
  }
  return openInTelegramBrowser(url.toString());
}

/**
 * Opens a web link, this site's own included, in Telegram's browser, leaving
 * the panel where it was: a document read from a dialog the customer has to
 * come back to. Returns false outside Telegram or for a non-web link.
 */
export function openInTelegramBrowser(href: string): boolean {
  if (!started) {
    return false;
  }
  let url: URL;
  try {
    url = new URL(href, window.location.href);
  } catch {
    return false;
  }
  if (url.protocol !== "https:" && url.protocol !== "http:") {
    return false;
  }
  let opened = false;
  attempt(() => {
    openLink(url.toString());
    opened = true;
  });
  return opened;
}

/**
 * Opens Telegram's own chat picker with `url` and a text ready to send.
 * Returns false outside Telegram, where the caller shares another way.
 */
export function shareThroughTelegram(url: string, text: string): boolean {
  if (!started) {
    return false;
  }
  let opened = false;
  attempt(() => {
    shareURL(url, text);
    opened = true;
  });
  return opened;
}

/**
 * Whether Telegram could still put an icon of the Mini App on the phone's home
 * screen. False where it cannot, and where the icon is already there.
 */
export async function canAddToHomeScreen(): Promise<boolean> {
  if (!started) {
    return false;
  }
  try {
    if (!addToHomeScreen.isAvailable() || !checkHomeScreenStatus.isAvailable()) {
      return false;
    }
    const status = await checkHomeScreenStatus({ timeout: 5_000 });
    // "unknown" is a phone whose launcher does not say; the prompt still works.
    return status === "missed" || status === "unknown";
  } catch {
    return false;
  }
}

/**
 * Asks Telegram to add the icon; Telegram shows its own prompt. `onAdded` runs
 * if the customer agrees. Returns what stops listening for that.
 */
export function promptAddToHomeScreen(onAdded: () => void): () => void {
  let off: () => void = () => undefined;
  attempt(() => {
    off = on("home_screen_added", onAdded, true);
    addToHomeScreen();
  });
  return off;
}

/** Whether Telegram can open an invoice over the page. */
export function canOpenTelegramInvoice(): boolean {
  if (!started) {
    return false;
  }
  try {
    return invoice.openUrl.isAvailable();
  } catch {
    return false;
  }
}

/**
 * Opens a Telegram invoice over the page and resolves with how it ended. The
 * answer is the client's word and settles nothing; the order says what was
 * paid.
 */
export async function openTelegramInvoice(url: string): Promise<InvoiceStatus> {
  return await invoice.openUrl(url);
}

/**
 * Whether Telegram can save a file for the page. Its web view drops a download
 * the page starts itself, so a file has to be handed to Telegram by address.
 */
export function canDownloadThroughTelegram(): boolean {
  if (!started) {
    return false;
  }
  try {
    return downloadFile.isAvailable();
  } catch {
    return false;
  }
}

/**
 * Asks Telegram to download `url` (https) under `fileName`. Telegram shows its
 * own prompt and fetches the address itself, without the page's cookies.
 */
export async function downloadThroughTelegram(url: string, fileName: string): Promise<void> {
  await downloadFile(url, fileName);
}
