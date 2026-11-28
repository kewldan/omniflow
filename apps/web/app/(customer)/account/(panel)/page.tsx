"use client";

import { Button } from "@omniflow/ui/button";
import { cn } from "@omniflow/ui/lib/utils";
import Link from "next/link";
import { useFormatter, useTranslations } from "next-intl";
import useSWR from "swr";
import type { PlanCatalogue } from "@/components/account/commerce/types";
import { SmartSummary } from "@/components/account/smart-summary";
import {
  AccountNotice,
  ListSkeleton,
  ServiceNotice,
  StaleDataNotice,
} from "@/components/account/state";
import {
  type AccountSubscription,
  phaseTone,
  SubscriptionHero,
} from "@/components/account/subscription-card";
import { type ApiError, apiFetch, fetcher } from "@/lib/api";
import { useSelectedSubscription } from "@/lib/selected-subscription";

type Overview = {
  customer: { id: string; locale: "en" | "ru"; timezone: string; status: string };
  subscriptions: AccountSubscription[];
  showSwitcher: boolean;
  degraded: boolean;
  /** Present only while maintenance or an incident is active. */
  notice?: { active: boolean; message?: string; expectedReturnAt?: string };
  /** A subscription that ended recently, with the customer's best live discount. */
  recovery?: {
    subscriptionId: string;
    label: string;
    endedAt: string;
    offer?: { kind: "percent" | "fixed"; value: number; expiresAt: string };
  };
};

/**
 * The dashboard.
 *
 * One screen answers the question the customer came with: is my subscription
 * working, and how long is left. Everything else on the page is reachable from
 * here rather than competing with it.
 *
 * One subscription is on screen at a time, opened out: status, expiry, traffic,
 * devices, renewal, and what the VPN is set to do, all within one phone screen.
 * A customer with several switches between them with tabs that already carry
 * each one's state, so nothing has to be scrolled through to find the one that
 * is about to lapse.
 */
export default function AccountDashboard() {
  const translate = useTranslations("account");
  const { data, error, isLoading, isValidating } = useSWR<Overview, ApiError>(
    "/v1/account/overview",
    fetcher,
  );
  const [selected, setSelected] = useSelectedSubscription();

  if (isLoading) {
    return <ListSkeleton />;
  }
  if (error) {
    return (
      <AccountNotice
        description={translate("states.errorDescription")}
        title={translate("states.error")}
        variant="danger"
      />
    );
  }
  if (!data || data.subscriptions.length === 0) {
    return (
      <div className="space-y-4">
        {/* A maintenance window matters most to somebody about to buy: purchases
            are paused during one, and a new customer used to find that out only
            from the refusal at the end of checkout. */}
        {data?.notice?.active && (
          <ServiceNotice
            expectedReturnAt={data.notice.expectedReturnAt}
            message={data.notice.message}
          />
        )}
        {/* The one thing somebody without a subscription can do here is get
            one, so the empty state offers it rather than describing it and
            leaving them to find the store in the tab bar. */}
        <AccountNotice
          action={
            <Button asChild>
              <Link href="/account/store">{translate("dashboard.emptyAction")}</Link>
            </Button>
          }
          description={translate("dashboard.emptyDescription")}
          title={translate("dashboard.empty")}
        />
      </div>
    );
  }

  // A remembered choice can outlive its subscription; the first one stands in.
  const current =
    data.subscriptions.find((subscription) => subscription.id === selected) ??
    data.subscriptions[0];

  return (
    <div className="space-y-4">
      {data.notice?.active && (
        <ServiceNotice
          expectedReturnAt={data.notice.expectedReturnAt}
          message={data.notice.message}
        />
      )}
      {data.degraded && <StaleDataNotice />}
      {data.recovery && <RecoveryCard recovery={data.recovery} />}
      <ReminderCards />

      {/* The count decides, not the installation's setting: a customer left
          with two subscriptions by a migration needs the way to the second. */}
      {data.subscriptions.length > 1 && (
        <SubscriptionTabs
          onSelect={setSelected}
          selected={current.id}
          subscriptions={data.subscriptions}
        />
      )}

      {/* aria-busy lets assistive technology know a background refresh is in
          flight without interrupting whatever it is reading. */}
      <section aria-busy={isValidating}>
        <SubscriptionHome
          key={current.id}
          subscription={current}
          tabbed={data.subscriptions.length > 1}
        />
      </section>
    </div>
  );
}

/**
 * A single subscription, opened out.
 *
 * The subscription as one card with its days left as the headline, then what
 * its VPN is set to do. The devices are a tile on the card that leads to their
 * own screen: listed here they pushed everything else below the fold, and three
 * red "Disconnect" buttons were the loudest thing on the page.
 */
function SubscriptionHome({
  subscription,
  tabbed,
}: {
  subscription: AccountSubscription;
  /** The subscription was picked from the tabs, which already name it. */
  tabbed: boolean;
}) {
  return (
    <div className="space-y-4">
      <SubscriptionHero
        named={!tabbed}
        renewHref={useRenewHref(subscription, tabbed)}
        subscription={subscription}
      />
      <SmartSummary provisioned={subscription.provisioned} subscriptionId={subscription.id} />
    </div>
  );
}

/**
 * Where "Renew" leads.
 *
 * Straight to the checkout for the customer's own plan, when the catalogue
 * names exactly one plan they hold, may extend, and that is this subscription's
 * — the checkout opens itself from the link. The store otherwise. The
 * subscription says only its plan's name, so with several subscriptions the
 * name is what ties one to a plan; the server still decides whether that
 * extension is allowed. The catalogue is the same one the store tab reads, so
 * this also has it ready.
 */
function useRenewHref(subscription: AccountSubscription, several: boolean): string {
  const { data } = useSWR<PlanCatalogue, ApiError>("/v1/account/plans", fetcher, {
    revalidateOnFocus: false,
    shouldRetryOnError: false,
  });
  const held = (data?.items ?? []).filter(
    (plan) =>
      plan.held &&
      plan.eligible &&
      plan.operations.includes("extension") &&
      (!several || plan.name === subscription.plan),
  );
  if (held.length !== 1) {
    return "/account/store";
  }
  const target = several ? `&subscription=${encodeURIComponent(subscription.id)}` : "";
  return `/account/checkout?renew=${encodeURIComponent(held[0].planVersionId)}${target}`;
}

/**
 * The subscriptions as tabs.
 *
 * Each tab says how its subscription is doing — the days left, in the colour
 * of its state — so the row is the overview the list of cards used to be, in
 * one line instead of a screen per subscription. Two or three share the width;
 * more scroll sideways rather than shrink below a readable name.
 *
 * Toggle buttons rather than ARIA tabs: there is one panel, re-rendered, and
 * the pressed state says everything a screen reader needs.
 */
function SubscriptionTabs({
  onSelect,
  selected,
  subscriptions,
}: {
  onSelect: (id: string) => void;
  selected: string;
  subscriptions: AccountSubscription[];
}) {
  const translate = useTranslations("account");
  // `min-w-0`: a fieldset is as wide as its content by default, which pushed a
  // third tab off the screen instead of letting the row scroll.
  return (
    <fieldset className="flex min-w-0 gap-1 overflow-x-auto rounded-xl border border-border bg-card p-1 [scrollbar-width:none]">
      <legend className="sr-only">{translate("dashboard.switcher")}</legend>
      {subscriptions.map((subscription) => {
        const tone = phaseTone(subscription);
        const pressed = subscription.id === selected;
        return (
          <button
            aria-pressed={pressed}
            className={cn(
              "flex min-h-12 min-w-[6.5rem] flex-1 flex-col justify-center gap-0.5 rounded-lg px-3 py-1.5 text-left transition-colors",
              "focus-visible:outline-none focus-visible:ring-[3px] focus-visible:ring-ring/40",
              "border",
              // The card's own ground under every tab, selected or not: the
              // warning and danger tones are text here, and on the grey track
              // this row used to have they fell short of 4.5:1 in the light theme.
              pressed ? "border-primary bg-accent/40" : "border-transparent hover:bg-well",
            )}
            key={subscription.id}
            onClick={() => onSelect(subscription.id)}
            type="button"
          >
            <span
              className={cn(
                "w-full truncate font-medium text-[14px]",
                !pressed && "text-muted-foreground",
              )}
            >
              {subscription.label}
            </span>
            <span
              className={cn(
                "flex items-center gap-1.5 text-[12.5px]",
                tone === "ok" ? "text-muted-foreground" : TAB_TONE[tone].text,
              )}
            >
              <span
                aria-hidden
                className={cn("size-1.5 shrink-0 rounded-full", TAB_TONE[tone].dot)}
              />
              {subscription.pendingOrderId
                ? translate("subscription.tabPending")
                : subscription.daysLeft > 0
                  ? `${subscription.daysLeft} ${translate("subscription.days", { count: subscription.daysLeft })}`
                  : translate("subscription.tabInactive")}
            </span>
          </button>
        );
      })}
    </fieldset>
  );
}

const TAB_TONE = {
  bad: { dot: "bg-destructive", text: "text-destructive" },
  ok: { dot: "bg-primary", text: "text-foreground" },
  warn: { dot: "bg-warning", text: "text-warning" },
} as const;

/**
 * Brings back a subscription that ended recently — the web side of the bot's
 * recovery message. It names the discount waiting for the customer, which the
 * checkout applies by itself, so there is no code to copy.
 */
function RecoveryCard({ recovery }: { recovery: NonNullable<Overview["recovery"]> }) {
  const translate = useTranslations("account.recovery");
  const format = useFormatter();
  return (
    <div className="space-y-3 rounded-xl border border-primary/40 bg-card p-4">
      <p className="font-semibold text-[15px]">{translate("title", { label: recovery.label })}</p>
      <p className="text-[13px] text-muted-foreground leading-relaxed">
        {translate("description", { ended: format.relativeTime(new Date(recovery.endedAt)) })}
      </p>
      {recovery.offer && recovery.offer.kind === "percent" ? (
        <p className="font-medium text-[13px] text-accent-foreground">
          {translate("offer", {
            percent: recovery.offer.value,
            until: format.dateTime(new Date(recovery.offer.expiresAt), {
              day: "numeric",
              hour: "2-digit",
              minute: "2-digit",
              month: "short",
            }),
          })}
        </p>
      ) : null}
      <Button asChild className="w-full" size="lg">
        <Link href="/account/store">{translate("action")}</Link>
      </Button>
    </div>
  );
}

const REMINDER_LINKS: Record<string, string> = {
  plans: "/account/store",
  connect: "/account/devices",
  wallet: "/account/wallet",
  support: "/account/support",
  home: "/account",
};

/**
 * The operator's reminders that hold for this customer now, as cards they can
 * act on or dismiss. Dismissing one also stops its messages in the bot.
 */
function ReminderCards() {
  const translate = useTranslations("account.reminders");
  const { data, mutate } = useSWR<
    { items: { id: string; title: string; body: string; route?: string }[] },
    ApiError
  >("/v1/account/reminders", fetcher);

  async function dismiss(id: string) {
    try {
      await apiFetch(`/v1/account/reminders/${id}/dismiss`, { method: "POST" });
      await mutate();
    } catch {
      // A card that stays is harmless; it is dismissed on the next try.
    }
  }

  return (
    <>
      {(data?.items ?? []).map((card) => (
        <div className="space-y-2 rounded-xl border border-border bg-card p-4" key={card.id}>
          <p className="font-semibold text-[15px]">{card.title}</p>
          <p className="whitespace-pre-line text-[13px] text-muted-foreground leading-relaxed">
            {card.body}
          </p>
          <div className="flex gap-2">
            {card.route && REMINDER_LINKS[card.route] ? (
              <Button asChild size="sm">
                <Link href={REMINDER_LINKS[card.route]}>{translate("open")}</Link>
              </Button>
            ) : null}
            <Button onClick={() => dismiss(card.id)} size="sm" variant="ghost">
              {translate("dismiss")}
            </Button>
          </div>
        </div>
      ))}
    </>
  );
}
