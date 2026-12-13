"use client";

import { Button } from "@omniflow/ui/button";
import { cn } from "@omniflow/ui/lib/utils";
import { Check, Copy, LogOut, type LucideIcon, Route, Star } from "lucide-react";
import Link from "next/link";
import { usePathname, useRouter, useSearchParams } from "next/navigation";
import { useTranslations } from "next-intl";
import { type ReactNode, useEffect, useState } from "react";
import useSWR from "swr";
import { AccountLiveUpdates } from "@/components/account/live-updates";
import { useMiniApp } from "@/components/account/miniapp";
import { NavBadge, useNavFacts } from "@/components/account/nav-facts";
import { AccountNotice } from "@/components/account/state";
import { NavIcon } from "@/components/admin/nav-icon";
import { useBrandName } from "@/components/brand-name";
import { LocaleSync } from "@/components/intl/locale-switch";
import { type AccountNavEntry, PROFILE_ENTRY, SIDEBAR, TABS } from "@/lib/account-navigation";
import { useAccount } from "@/lib/account-session";
import { apiFetch, fetcher } from "@/lib/api";
import { flushReferralAttribution, rememberReferralCode } from "@/lib/referral";
import { starsProduct, useShopProducts } from "@/lib/shop-products";
import { signInPath } from "@/lib/sign-in-path";
import { useSmartEnabled } from "@/lib/smart-enabled";
import { launchTarget } from "@/lib/start-param";
import { setTelegramSettingsButton, takeTelegramStartParam } from "@/lib/tma";

/**
 * The tabs a Mini App in lite mode keeps: the errands a customer opens the bot's
 * Mini App for. Everything else stays reachable from the bot itself.
 */
const LITE_TABS = new Set(["subscriptions", "store", "support"]);

/**
 * Section pages that open straight into their content with no heading of their
 * own. The shell names them with their navigation label, so every page has
 * one `<h1>` — what a screen reader lists first and what tells a desktop
 * visitor, who has no phone header, where they are. Pages that write their
 * own heading (support, news, preferences, a subscription) are not listed.
 */
const UNTITLED_SECTIONS: Record<string, string> = {
  "/account": "nav.subscriptions",
  "/account/devices": "nav.devices",
  "/account/orders": "nav.orders",
  "/account/privacy": "account.hub.privacy",
  "/account/profile": "nav.profile",
  "/account/referrals": "account.referralSwitch.title",
  "/account/referrals/partner": "account.referralSwitch.title",
  "/account/gifts": "nav.gifts",
  "/account/bonuses": "nav.bonuses",
  "/account/bonuses/loyalty": "account.loyalty.title",
  "/account/security": "nav.security",
  "/account/wallet": "nav.wallet",
  "/account/renewal": "nav.renewal",
  "/account/offers": "nav.offers",
};

/**
 * Which tab a page belongs to.
 *
 * Every page sits under `/account`, the subscriptions tab's own address, so a
 * longest-prefix match lit "Subscriptions" for every page outside the bar —
 * announcements reached from support, security reached from the account tab.
 * A page is placed by where the customer reached it from instead.
 */
const SECTIONS: [prefix: string, tab: string][] = [
  ["/account/servers", "subscriptions"],
  ["/account/store", "store"],
  ["/account/shop", "store"],
  ["/account/orders", "store"],
  ["/account/checkout", "store"],
  ["/account/wallet", "profile"],
  ["/account/support", "support"],
  ["/account/news", "support"],
  ["/account/profile", "profile"],
  ["/account/preferences", "profile"],
  ["/account/security", "profile"],
  ["/account/privacy", "profile"],
  ["/account/bonuses", "bonuses"],
  ["/account/referrals", "bonuses"],
  ["/account/gifts", "bonuses"],
  ["/account/offers", "bonuses"],
  ["/account/renewal", "profile"],
];

function sectionOf(pathname: string): string {
  const match = SECTIONS.find(
    ([prefix]) => pathname === prefix || pathname.startsWith(`${prefix}/`),
  );
  return match ? match[1] : "subscriptions";
}

/**
 * The label key for a tab: "Subscription" for a customer with exactly one,
 * which is most of them, and "Subscriptions" otherwise — the plural named a
 * list that was never there. The overview is the dashboard's own read, so
 * on the dashboard this costs nothing extra.
 */
function useNavKey(): (key: string) => string {
  const { session } = useAccount();
  const { data } = useSWR<{ subscriptions?: unknown[] }>(
    session ? "/v1/account/overview" : null,
    fetcher,
    { revalidateOnFocus: false },
  );
  const single = data?.subscriptions?.length === 1;
  return (key: string) => (key === "subscriptions" && single ? "nav.subscription" : `nav.${key}`);
}

/** The longest matching prefix, so a detail route keeps its section lit. */
function isActive(pathname: string, href: string): boolean {
  if (href === "/account") {
    return pathname === "/account";
  }
  return pathname === href || pathname.startsWith(`${href}/`);
}

/**
 * The customer panel's frame.
 *
 * Below `md` this is the phone layout it was built as: one column under the
 * page heading, and a floating tab bar. At `md` and above it becomes a desktop
 * application — a persistent sidebar carrying every destination, and a content
 * column wide enough to use the screen. The earlier build served the phone
 * layout to every viewport, which put a 410px column and a thumb-sized tab bar
 * in the middle of a 1440px window; the customer opening the *web* panel rather
 * than the bot is, by definition, the one not on a phone.
 */
export function AccountShell({ children }: { children: ReactNode }) {
  const translate = useTranslations("account");
  const navKey = useNavKey();
  const { error, loading, session, signedOut, unavailable } = useAccount();
  const pathname = usePathname();
  const search = useSearchParams();
  const router = useRouter();
  const { inMiniApp, lite } = useMiniApp();
  const tabs = lite ? TABS.filter((tab) => LITE_TABS.has(tab.key)) : TABS;

  // Signing in is the only thing a signed-out visitor can do here, so the panel
  // sends them to do it instead of rendering a card whose single button does.
  // The path they were on travels along, so a customer whose session ended on
  // an order page comes back to that order rather than to the dashboard.
  useEffect(() => {
    if (signedOut) {
      const query = search.toString();
      router.replace(signInPath(query ? `${pathname}?${query}` : pathname));
    }
  }, [pathname, router, search, signedOut]);

  // A referral code carried through sign-in is attributed on the first render
  // that has a session, and an invite link that opened a panel page directly
  // is picked up here too. The helper forgets the code either way.
  //
  // A `t.me/<bot>?startapp=…` link does the same from inside Telegram, and may
  // name a screen. It is acted on only with a session, so signing in first
  // does not spend it, and pushed rather than replaced, so Telegram's back
  // button has the front page to return to.
  useEffect(() => {
    rememberReferralCode(search.get("ref"));
    if (session) {
      const target = launchTarget(takeTelegramStartParam());
      rememberReferralCode(target.referral);
      void flushReferralAttribution();
      if (target.path) {
        router.push(target.path);
      }
    }
  }, [router, search, session]);

  // "Settings" in Telegram's own menu leads to the settings on the profile
  // screen, which the lite navigation has no other way into.
  const signedIn = Boolean(session);
  useEffect(() => {
    if (inMiniApp && signedIn) {
      return setTelegramSettingsButton(() => router.push("/account/profile#settings"));
    }
  }, [inMiniApp, router, signedIn]);

  if (loading || signedOut) {
    return <ShellSkeleton />;
  }
  if (unavailable) {
    return (
      <SignedOutNotice
        description={translate("states.unavailableDescription")}
        title={translate("states.unavailable")}
      />
    );
  }
  if (error || !session) {
    return (
      <SignedOutNotice
        action={<Button onClick={() => router.refresh()}>{translate("states.retry")}</Button>}
        description={translate("states.errorDescription")}
        title={translate("states.error")}
      />
    );
  }

  const pageTitle = UNTITLED_SECTIONS[pathname];
  return (
    <div className="flex min-h-dvh flex-col bg-background md:flex-row">
      <LocaleSync preferred={session.customer.locale} />
      {/* Mounted only with a session: the stream answers 401 without one, and
          EventSource would retry it forever. */}
      <AccountLiveUpdates />
      <DesktopSidebar
        customerId={session.customer.id}
        lite={lite}
        pathname={pathname}
        tabs={tabs}
      />

      <div className="flex min-w-0 flex-1 flex-col">
        {/* No title bar on a phone. The heading below says where the
            customer is, the tab bar gets them between sections, and the way
            back from a deeper screen is the system's own — the back gesture or
            button, or Telegram's inside the Mini App. A bar repeating the
            service name cost the top of every screen for none of that. */}
        {/* The page is a column on a phone — content, then the sticky tab bar,
            which takes its own room at the end — so it is the screen's height
            and no more, and the content needs only a little air above the bar. */}
        <main className="mx-auto w-full max-w-lg flex-1 px-4 pt-3 pb-4 md:max-w-3xl md:px-8 md:pt-8 md:pb-16">
          {pageTitle ? (
            <h1 className="mb-4 font-semibold text-[19px] tracking-[-0.02em]">
              {translate(pageTitle === "nav.subscriptions" ? navKey("subscriptions") : pageTitle)}
            </h1>
          ) : null}
          {children}
        </main>
      </div>

      <TabBar pathname={pathname} tabs={tabs} />
    </div>
  );
}

/**
 * The desktop navigation.
 *
 * It carries the same five destinations as the bar plus the ones a phone hides
 * behind the account tab, because the constraint that justified hiding them —
 * five is all a thumb bar can hold — does not apply to a column with room left
 * over.
 */
function DesktopSidebar({
  customerId,
  lite,
  pathname,
  tabs,
}: {
  customerId: string;
  lite: boolean;
  pathname: string;
  tabs: typeof TABS;
}) {
  const translate = useTranslations("account");
  const navKey = useNavKey();
  const serviceName = useBrandName(translate("nav.title"));
  // The smart subscription's screen belongs to a subscription, but customers
  // look for it in the menu; it is listed while the operator runs the module.
  const smart = useSmartEnabled();
  // Stars sell often enough to have their own entry; it leads straight to
  // the product rather than to a one-item shop.
  const stars = starsProduct(useShopProducts());

  const facts = useNavFacts();

  // In lite mode the sidebar is the bar's three errands and nothing else.
  const groups = lite
    ? [{ items: tabs, key: "main" }]
    : SIDEBAR.map((group) => ({
        ...group,
        items: group.items.filter((item) => item.key !== "renewal" || facts.renewal),
      })).filter((group) => group.items.length > 0);
  // The entries that exist only on some installations sit after the one they
  // belong with: the smart subscription after the subscription, Stars after
  // the shop.
  const after: Record<string, AccountNavEntry | undefined> = {
    store: stars ? { href: `/account/shop/${stars.id}`, icon: Star, key: "stars" } : undefined,
    subscriptions: smart ? { href: "/account/servers", icon: Route, key: "servers" } : undefined,
  };

  return (
    <aside className="sticky top-0 hidden h-dvh w-64 shrink-0 flex-col border-chrome-border border-r bg-chrome md:flex">
      <div className="flex flex-col gap-0.5 px-5 pt-6 pb-5">
        <span className="font-semibold text-[15px] tracking-[-0.01em]">{serviceName}</span>
        <span className="text-[12px] text-subtle-foreground">{translate("nav.subtitle")}</span>
      </div>

      <nav aria-label={translate("nav.tabs")} className="flex-1 overflow-y-auto px-3 pb-2">
        {groups.map((group) => (
          <div key={group.key}>
            {group.key === "main" ? null : (
              <p className="px-3 pt-4 pb-1.5 font-semibold text-[13px] text-muted-foreground">
                {translate(`nav.groups.${group.key}`)}
              </p>
            )}
            <ul className="flex flex-col gap-0.5">
              {group.items
                .flatMap((item) => [item, after[item.key]])
                .filter((item): item is AccountNavEntry => Boolean(item))
                .map((item) => (
                  <SidebarLink
                    animation={item.key}
                    badge={item.key === "support" ? facts.unread : 0}
                    href={item.href}
                    icon={item.icon}
                    key={item.href}
                    // Under its own heading the rewards overview is named for
                    // what it is, not a second "Rewards".
                    label={translate(item.key === "bonuses" ? "nav.overview" : navKey(item.key))}
                    pathname={pathname}
                  />
                ))}
            </ul>
          </div>
        ))}
      </nav>

      <AccountFooter customerId={customerId} pathname={lite ? null : pathname} />
    </aside>
  );
}

function SidebarLink({
  animation,
  badge = 0,
  href,
  icon: Icon,
  label,
  pathname,
}: {
  /**
   * The entry's animation under /lottie/account, played on hover and tap.
   * Required: every sidebar entry is animated.
   */
  animation: string;
  /** Something waiting behind the entry; drawn as a count when above zero. */
  badge?: number;
  href: string;
  icon?: LucideIcon;
  label: string;
  pathname: string;
}) {
  const active = isActive(pathname, href);
  const [play, setPlay] = useState(0);
  return (
    <li>
      <Link
        aria-current={active ? "page" : undefined}
        className={cn(
          "flex items-center gap-2.5 rounded-md px-3 py-2 text-[13.5px] transition-colors",
          "focus-visible:outline-2 focus-visible:outline-ring focus-visible:outline-offset-2",
          active
            ? "bg-accent font-medium text-foreground"
            : "text-muted-foreground hover:bg-accent/60 hover:text-foreground",
        )}
        href={href}
        onClick={() => setPlay((count) => count + 1)}
        onMouseEnter={() => setPlay((count) => count + 1)}
      >
        {Icon ? (
          <NavIcon animation={animation} icon={Icon} play={play} set="account" />
        ) : (
          <span aria-hidden className="size-4" />
        )}
        <span className="min-w-0 flex-1 truncate">{label}</span>
        <NavBadge count={badge} />
      </Link>
    </li>
  );
}

/**
 * Who is signed in, and the way out.
 *
 * The identifier is here because it is the one thing support will ask for and
 * the panel never used to show. It is shown by its ends, which are enough to
 * recognise it, and a tap copies all of it, which is how it reaches support.
 */
function AccountFooter({
  customerId,
  pathname,
}: {
  customerId: string;
  /** Where the customer is; null leaves the profile entry out (lite mode). */
  pathname: string | null;
}) {
  const translate = useTranslations("account");
  const router = useRouter();
  const [busy, setBusy] = useState(false);
  const [failed, setFailed] = useState(false);
  const [copied, setCopied] = useState(false);

  return (
    <div className="border-chrome-border border-t px-3 py-3">
      {pathname !== null && (
        <ul className="pb-2">
          <SidebarLink
            animation={PROFILE_ENTRY.key}
            href={PROFILE_ENTRY.href}
            icon={PROFILE_ENTRY.icon}
            label={translate("nav.profile")}
            pathname={pathname}
          />
        </ul>
      )}
      <div className="flex items-start gap-2.5 px-2 pb-2">
        <AccountPicture />
        <button
          className="group min-w-0 rounded-md text-left focus-visible:outline-2 focus-visible:outline-ring focus-visible:outline-offset-2"
          onClick={() => {
            void navigator.clipboard?.writeText(customerId).then(
              () => {
                setCopied(true);
                window.setTimeout(() => setCopied(false), 2000);
              },
              () => undefined,
            );
          }}
          title={customerId}
          type="button"
        >
          <p className="font-semibold text-[13px] text-muted-foreground">
            {translate(copied ? "nav.copied" : "nav.accountId")}
          </p>
          <p className="flex items-center gap-1.5 text-[12px] text-muted-foreground group-hover:text-foreground">
            {`${customerId.slice(0, 8)}…${customerId.slice(-7)}`}
            {copied ? (
              <Check aria-hidden className="size-3 text-success" />
            ) : (
              <Copy aria-hidden className="size-3 opacity-60" />
            )}
          </p>
          {/* Said after the visible text, so the button's name starts with what
              is on screen and still says what pressing it does. */}
          <span className="sr-only">{translate("nav.copyAccountId")}</span>
        </button>
      </div>
      <Button
        className="w-full justify-start gap-2.5 px-3 text-[13.5px] text-muted-foreground"
        disabled={busy}
        onClick={async () => {
          setBusy(true);
          setFailed(false);
          try {
            await apiFetch("/v1/account/auth/logout", { method: "POST" });
            router.replace("/account/sign-in?signedOut=1");
          } catch {
            // Reported in place rather than through the toaster: this component
            // is in every account route's bundle, and pulling the toast runtime
            // into all of them for one failure path costs more than it explains.
            setFailed(true);
            setBusy(false);
          }
        }}
        size="sm"
        variant="destructive-ghost"
      >
        <LogOut aria-hidden className="size-4" />
        {translate("nav.signOut")}
      </Button>
      {failed && (
        <p className="px-3 pt-1.5 text-[11px]" role="alert">
          {translate("nav.signOutFailed")}
        </p>
      )}
    </div>
  );
}

function TabBar({ pathname, tabs }: { pathname: string; tabs: typeof TABS }) {
  const translate = useTranslations("account");
  const navKey = useNavKey();
  // How many times each tab was tapped; every change plays its icon once.
  const [plays, setPlays] = useState<Record<string, number>>({});
  const facts = useNavFacts();
  // The tab just tapped. The pill moves to it at once rather than when the new
  // address commits, which on a slow connection is long enough for a tap to
  // look ignored. Any change of address — the tapped one arriving, or the back
  // gesture — forgets it, and the address decides again.
  const [tapped, setTapped] = useState<string | null>(null);
  const [seen, setSeen] = useState(pathname);
  if (seen !== pathname) {
    setSeen(pathname);
    setTapped(null);
  }
  const section = tapped ?? sectionOf(pathname);
  const activeIndex = Math.max(
    0,
    tabs.findIndex((tab) => tab.key === section),
  );

  return (
    <nav
      aria-label={translate("nav.tabs")}
      className="pointer-events-none sticky bottom-0 z-10 px-4 pt-2 pb-6 md:hidden"
    >
      <div className="pointer-events-auto relative mx-auto flex max-w-lg rounded-full border border-[color:var(--glass-border)] bg-[color:var(--glass)] p-1.5 shadow-[var(--glass-shadow)] backdrop-blur-[22px] backdrop-saturate-150">
        {/* The travelling pill. It is decorative, so it is hidden from assistive
            technology — the current tab is announced by aria-current instead. */}
        <span
          aria-hidden
          className="absolute top-1.5 bottom-1.5 left-1.5 rounded-full bg-[color:var(--glass-pill)] shadow-[inset_0_1px_0_rgb(255_255_255/0.18)] transition-transform duration-[440ms] ease-[cubic-bezier(0.22,1,0.3,1)] motion-reduce:transition-none"
          style={{
            transform: `translateX(${activeIndex * 100}%)`,
            width: `calc((100% - 0.75rem) / ${tabs.length})`,
          }}
        />
        {tabs.map((tab, index) => {
          const Icon = tab.icon;
          const active = index === activeIndex;
          return (
            <Link
              aria-current={active ? "page" : undefined}
              className={cn(
                "relative flex flex-1 flex-col items-center gap-1 rounded-full py-1.5 transition-colors",
                "focus-visible:outline-2 focus-visible:outline-ring focus-visible:outline-offset-2",
                active ? "text-foreground" : "text-subtle-foreground",
              )}
              href={tab.href}
              key={tab.href}
              onClick={(event) => {
                setPlays((all) => ({ ...all, [tab.key]: (all[tab.key] ?? 0) + 1 }));
                // A modified click opens a new tab and leaves this page where it is.
                if (!(event.metaKey || event.ctrlKey || event.shiftKey || event.altKey)) {
                  setTapped(tab.key);
                }
              }}
            >
              {/* A flex box, so the icon keeps its size: an inline one has none. */}
              <span className="relative flex">
                <NavIcon
                  animation={tab.key}
                  className="size-[19px]"
                  icon={Icon}
                  play={plays[tab.key] ?? 0}
                  set="account"
                />
                {/* A reply is waiting. The count is on the support page; here a
                    dot is enough to say "look", and the link's name says the
                    rest to a screen reader. */}
                {tab.key === "support" && facts.unread > 0 && (
                  <span
                    className="absolute size-2 rounded-full bg-primary"
                    style={{ right: -4, top: -2 }}
                  >
                    <span className="sr-only">{translate("support.tickets.answered")}</span>
                  </span>
                )}
              </span>
              {/* Four labels have room for 11px; five do not on a 360px phone. */}
              <span className="font-medium" style={{ fontSize: tabs.length > 4 ? 10 : 11 }}>
                {translate(navKey(tab.key))}
              </span>
            </Link>
          );
        })}
      </div>
    </nav>
  );
}

/** The frame while the session is still loading, so the page does not jump. */
function ShellSkeleton() {
  return (
    <div className="min-h-dvh bg-background md:flex">
      <div className="hidden h-dvh w-64 shrink-0 border-chrome-border border-r bg-chrome md:block" />
      <div className="flex min-h-dvh flex-1 flex-col">
        <div className="mx-auto w-full max-w-lg flex-1 space-y-3 px-4 pt-4 md:max-w-3xl md:px-8 md:pt-8">
          <div className="h-16 animate-pulse rounded-lg bg-card" />
          <div className="h-40 animate-pulse rounded-lg bg-card" />
          <div className="h-40 animate-pulse rounded-lg bg-card" />
        </div>
      </div>
    </div>
  );
}

function SignedOutNotice({
  action,
  description,
  title,
}: {
  action?: ReactNode;
  description: string;
  title: string;
}) {
  return (
    <main className="mx-auto flex min-h-dvh max-w-lg items-center px-6">
      <AccountNotice action={action} description={description} title={title} variant="forbidden" />
    </main>
  );
}

/**
 * The customer's Telegram photo, served by the installation (Telegram's own
 * picture hosts are not reachable everywhere). Nothing is drawn for a
 * customer without one.
 */
function AccountPicture() {
  const [failed, setFailed] = useState(false);
  if (failed) {
    return null;
  }
  return (
    // biome-ignore lint/performance/noImgElement: a private, same-origin photo the API serves
    <img
      alt=""
      className="mt-0.5 size-8 shrink-0 rounded-full object-cover"
      height={32}
      onError={() => setFailed(true)}
      src="/v1/account/avatar"
      width={32}
    />
  );
}
