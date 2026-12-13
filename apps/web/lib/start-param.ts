/**
 * The `startapp` argument of a link that opened the panel as a Mini App:
 * `t.me/<bot>?startapp=<argument>`.
 *
 * The grammar is the bot's own (`/start <argument>`) where the two overlap, so
 * a code works the same from either kind of link: `ref_<code>` is an invite,
 * `coupon_<code>` a code to redeem, `pay_<order>` an order to finish. A bare
 * word opens the screen of that name. An advertising campaign, `c_<code>`, is
 * not read here: the API credits it from the launch data Telegram signed.
 */

/** Screens a link may open by name. */
const SCREENS = new Set([
  "bonuses",
  "devices",
  "gifts",
  "news",
  "offers",
  "orders",
  "preferences",
  "profile",
  "referrals",
  "renewal",
  "store",
  "support",
  "wallet",
]);

const CODE = /^[A-Za-z0-9_-]{3,57}$/;
const REFERRAL = /^[A-Za-z0-9_-]{3,32}$/;
const ORDER = /^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$/i;

export type LaunchTarget = {
  /** Where to take the customer; absent for a link that only carries a code. */
  path?: string;
  /** The inviter's code. */
  referral?: string;
};

/** Reads a start argument. Anything unrecognised opens the panel as usual. */
export function launchTarget(argument: string | null | undefined): LaunchTarget {
  if (!argument) {
    return {};
  }
  if (SCREENS.has(argument)) {
    return { path: `/account/${argument}` };
  }
  const separator = argument.indexOf("_");
  const kind = argument.slice(0, separator);
  const value = argument.slice(separator + 1);
  if (kind === "ref" && REFERRAL.test(value)) {
    return { referral: value };
  }
  if (kind === "coupon" && CODE.test(value)) {
    return { path: `/account/bonuses?code=${encodeURIComponent(value)}` };
  }
  if (kind === "pay" && ORDER.test(value)) {
    return { path: `/account/orders/${value.toLowerCase()}` };
  }
  return {};
}

/**
 * A link that opens the panel inside Telegram with a code in it, or null when
 * the bot has no main Mini App or the code does not fit a start argument; the
 * caller then shares the panel's web address.
 */
export function appLinkWith(
  appLink: string | undefined,
  kind: "coupon" | "ref",
  code: string,
): string | null {
  const shape = kind === "ref" ? REFERRAL : CODE;
  return appLink && shape.test(code) ? `${appLink}${kind}_${code}` : null;
}
