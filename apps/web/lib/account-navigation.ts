import {
  BadgePercent,
  Gift,
  Layers,
  LifeBuoy,
  type LucideIcon,
  Megaphone,
  ReceiptText,
  RefreshCw,
  ShieldCheck,
  Smartphone,
  Store,
  Tag,
  UserPlus,
  UserRound,
  Wallet,
} from "lucide-react";

/**
 * The customer panel's navigation.
 *
 * Every entry plays an animation from /lottie/account/<key>.lottie on hover
 * and tap; lib/sidebar-animations.test.ts fails when one is missing.
 */
export type AccountNavEntry = { href: string; icon: LucideIcon; key: string };

/**
 * The phone's tab bar.
 *
 * Five destinations, chosen by what a customer comes back for rather than by
 * how the API is divided: the subscription, paying for it, what they can get,
 * help, and everything else. The wallet had a tab of its own and lost it: a
 * balance is looked at where it is spent, and in the first week on production
 * there were two top-ups against thirty-one plan payments. It is the first row
 * of the profile tab now, with the balance on it. Its place went to rewards —
 * the discount a customer already has, offers made to them, inviting a friend —
 * which were spread over three screens, two of them unreachable from a phone.
 *
 * The bar sizes its indicator from the count, so this list is the only place
 * that has to change when a destination is added or removed.
 */
export const TABS: AccountNavEntry[] = [
  { href: "/account", icon: Layers, key: "subscriptions" },
  { href: "/account/store", icon: Store, key: "store" },
  { href: "/account/bonuses", icon: BadgePercent, key: "bonuses" },
  { href: "/account/support", icon: LifeBuoy, key: "support" },
  { href: "/account/profile", icon: UserRound, key: "profile" },
];

const [SUBSCRIPTIONS, STORE, BONUSES, SUPPORT, PROFILE] = TABS as [
  AccountNavEntry,
  AccountNavEntry,
  AccountNavEntry,
  AccountNavEntry,
  AccountNavEntry,
];

const WALLET: AccountNavEntry = { href: "/account/wallet", icon: Wallet, key: "wallet" };
const ORDERS: AccountNavEntry = { href: "/account/orders", icon: ReceiptText, key: "orders" };
const RENEWAL: AccountNavEntry = { href: "/account/renewal", icon: RefreshCw, key: "renewal" };
const DEVICES: AccountNavEntry = { href: "/account/devices", icon: Smartphone, key: "devices" };
const REFERRALS: AccountNavEntry = { href: "/account/referrals", icon: UserPlus, key: "referrals" };
const OFFERS: AccountNavEntry = { href: "/account/offers", icon: Tag, key: "offers" };
const GIFTS: AccountNavEntry = { href: "/account/gifts", icon: Gift, key: "gifts" };
const NEWS: AccountNavEntry = { href: "/account/news", icon: Megaphone, key: "news" };
const SECURITY: AccountNavEntry = { href: "/account/security", icon: ShieldCheck, key: "security" };

/** A heading and the destinations under it; the heading is `nav.groups.<key>`. */
export type AccountNavGroup = { items: AccountNavEntry[]; key: string };

/**
 * What the customer pays with and paid for, and what they can get.
 *
 * The desktop sidebar lists both groups under these headings; the rewards
 * group opens with its overview, which on a phone is the tab. The profile
 * tab's menu lists the first group only — the second is a tab there.
 *
 * `renewal` is shown only while the installation offers automatic renewal;
 * whoever renders the group asks the API.
 */
export const GROUPS: AccountNavGroup[] = [
  { items: [WALLET, ORDERS, RENEWAL], key: "money" },
  { items: [BONUSES, REFERRALS, OFFERS, GIFTS], key: "bonuses" },
];

/**
 * The desktop sidebar, top to bottom.
 *
 * It opens with the subscription and what belongs to it, then buying, then
 * the groups above, then help. A sidebar has the room a thumb bar lacks, so
 * these are not one level down; the order is by how often each is needed, not
 * by which subsystem owns it. The shell adds the conditional entries — the
 * smart subscription after the subscription, Stars after the shop — where they
 * belong, and puts the profile at the foot of the column beside the account's
 * identifier and the way out, where a desktop application keeps "you".
 * Sessions and security are a row of the profile, as on a phone: listing them
 * here as well made the column longer than a laptop screen.
 */
export const SIDEBAR: AccountNavGroup[] = [
  { items: [SUBSCRIPTIONS, DEVICES, STORE], key: "main" },
  ...GROUPS,
  { items: [SUPPORT, NEWS], key: "help" },
];

/** The profile tab, which the sidebar places in its footer. */
export const PROFILE_ENTRY = PROFILE;

/** The devices entry, for the profile tab's own "connection" group. */
export const DEVICES_ENTRY = DEVICES;

/** The announcements entry, which the profile tab lists beside its documents. */
export const NEWS_ENTRY = NEWS;

/** Every destination outside the bar, for the checks that walk them all. */
export const SECONDARY: AccountNavEntry[] = [
  ...GROUPS.flatMap((group) => group.items),
  DEVICES,
  NEWS,
  SECURITY,
];

/**
 * Entries the sidebar shows only when they apply — the Stars product, the
 * smart subscription — linked by the shell itself. Listed so their
 * animations are checked like the rest.
 */
export const CONDITIONAL_ENTRY_KEYS = ["stars", "servers"] as const;

/** Every animation the customer panel's navigation plays. */
export const ACCOUNT_ANIMATION_KEYS = [
  ...TABS.map((tab) => tab.key),
  ...SECONDARY.map((item) => item.key),
  ...CONDITIONAL_ENTRY_KEYS,
];
