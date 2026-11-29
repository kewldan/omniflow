"use client";

import { Button } from "@omniflow/ui/button";
import { cn } from "@omniflow/ui/lib/utils";
import {
  ChevronRight,
  Gauge,
  KeyRound,
  Receipt,
  RefreshCw,
  Settings,
  ShoppingBag,
} from "lucide-react";
import Link from "next/link";
import { useFormatter, useNow, useTranslations } from "next-intl";
import useSWR from "swr";

import { type ApiError, fetcher } from "@/lib/api";

/** Mirrors the AccountSubscription schema in api/openapi.yaml. */
export type AccountSubscription = {
  id: string;
  slot: number;
  label: string;
  plan: string;
  phase:
    | "none"
    | "provisioning"
    | "active"
    | "expiring_soon"
    | "grace"
    | "limited"
    | "disabled"
    | "paused"
    | "expired"
    | "failed";
  endsAt?: string;
  daysLeft: number;
  provisioned: boolean;
  live: boolean;
  traffic: { usedBytes: number; limitBytes?: number | null; unlimited: boolean; percent: number };
  devices: { used: number; limit?: number | null; unlimited: boolean };
  /** The unpaid order that opened this subscription, while nothing has been provisioned. */
  pendingOrderId?: string;
  /** When Remnawave last saw a connection; `online` while it is under a minute old. */
  lastOnlineAt?: string;
  online?: boolean;
};

/**
 * What a subscription's primary control should be.
 *
 * "Connect" is the right answer only for a subscription that has been
 * provisioned and is usable. A card for an unpaid purchase led to a connect
 * screen that answered 409; an expired one led to a link that no longer
 * worked, with no way to the store from the place the customer was looking.
 */
export function primaryAction(
  subscription: AccountSubscription,
): "pay" | "connect" | "renew" | "browse" {
  if (subscription.pendingOrderId) {
    return "pay";
  }
  if (!subscription.provisioned) {
    return "browse";
  }
  switch (subscription.phase) {
    case "expired":
    case "disabled":
    case "none":
    case "failed":
      return "renew";
    default:
      return "connect";
  }
}

/** The phase sentence, with "payment pending" taking precedence over "not active". */
export function usePhaseLabel() {
  const translate = useTranslations("account");
  const format = useFormatter();
  return (subscription: AccountSubscription) => {
    if (subscription.pendingOrderId) {
      return translate("subscription.phase.payment_pending");
    }
    return subscription.endsAt
      ? translate(`subscription.phase.${subscription.phase}`, {
          date: format
            .dateTime(new Date(subscription.endsAt), {
              day: "numeric",
              month: "long",
              year: "numeric",
            })
            // "2026 г." stays on one line: a narrow row used to break before
            // the abbreviation and leave it alone on the next.
            .replace(/\s(\S{1,2}\.)$/, "\u00a0$1"),
        })
      : translate(`subscription.phase.${subscription.phase}`, { date: "" });
  };
}

/**
 * Which tone a phase renders in.
 *
 * The mapping lives here rather than in each screen so the dot beside a name and
 * the sentence under it can never disagree about how bad a state is.
 */
const PHASE_TONE: Record<AccountSubscription["phase"], "ok" | "warn" | "bad"> = {
  active: "ok",
  disabled: "bad",
  expired: "bad",
  expiring_soon: "warn",
  failed: "bad",
  grace: "warn",
  limited: "warn",
  // Warn rather than bad: a paused subscription is not working *and* nothing is
  // being lost, which is a different thing from expired and reads differently.
  paused: "warn",
  none: "bad",
  provisioning: "warn",
};

/** The tone of a subscription's state; an unpaid order always reads as a warning. */
export function phaseTone(subscription: AccountSubscription): "ok" | "warn" | "bad" {
  return subscription.pendingOrderId ? "warn" : PHASE_TONE[subscription.phase];
}

const TONE_CLASS = {
  bad: "text-destructive",
  ok: "text-foreground",
  warn: "text-warning",
} as const;

const DOT_CLASS = {
  bad: "bg-destructive",
  ok: "bg-primary",
  warn: "bg-warning",
} as const;

/** Renders a byte count the way the customer reads it, not as a raw integer. */
export function useByteFormatter() {
  const format = useFormatter();
  return (bytes: number) => {
    const gigabytes = bytes / 1024 ** 3;
    if (gigabytes >= 1024) {
      return `${format.number(gigabytes / 1024, { maximumFractionDigits: 2 })} TB`;
    }
    if (gigabytes >= 1) {
      return `${format.number(gigabytes, { maximumFractionDigits: 1 })} GB`;
    }
    return `${format.number(bytes / 1024 ** 2, { maximumFractionDigits: 0 })} MB`;
  };
}

/**
 * The traffic bar and the sentence that says the same thing in words.
 *
 * The textual equivalent is not a tooltip or a visually-hidden label bolted on
 * afterwards: it is the line above the bar, visible to everyone. The bar carries
 * `role="img"` with that same sentence as its accessible name, so a screen
 * reader gets one clear statement rather than a progressbar reading out a bare
 * percentage that means nothing without its ceiling.
 */
export function TrafficMeter({ traffic }: { traffic: AccountSubscription["traffic"] }) {
  const translate = useTranslations("account");
  const formatBytes = useByteFormatter();

  const summary = traffic.unlimited
    ? translate("subscription.trafficUnlimited", { used: formatBytes(traffic.usedBytes) })
    : translate("subscription.trafficUsed", {
        limit: formatBytes(traffic.limitBytes ?? 0),
        used: formatBytes(traffic.usedBytes),
      });

  return (
    <div className="space-y-2">
      <p className="text-[12.5px] text-muted-foreground">{summary}</p>
      {!traffic.unlimited && (
        <div aria-label={summary} className="h-1 overflow-hidden rounded-full bg-muted" role="img">
          <div
            className={cn(
              "h-full rounded-full transition-[width] duration-700 ease-emphasis motion-reduce:transition-none",
              traffic.percent >= 100 ? "bg-destructive" : "bg-primary",
            )}
            style={{ width: `${traffic.percent}%` }}
          />
        </div>
      )}
    </div>
  );
}

/**
 * The state a subscription is in, in words, with the days left beside it.
 *
 * Shared between the dashboard card and the subscription page so the two can
 * never disagree. The detail page used to show neither: a customer who opened it
 * to find out when their subscription ends was told its name and its traffic and
 * left to guess the rest.
 */
export function SubscriptionStatus({ subscription }: { subscription: AccountSubscription }) {
  const translate = useTranslations("account");
  const phaseLabel = usePhaseLabel();
  const format = useFormatter();
  // An explicit clock, ticking each minute, so "last connected an hour ago"
  // keeps up with a dashboard left open and next-intl has no fallback to warn about.
  const now = useNow({ updateInterval: 60_000 });
  const tone = phaseTone(subscription);

  const status = phaseLabel(subscription);

  const devices = subscription.devices.unlimited
    ? translate("subscription.devicesUnlimited", { used: subscription.devices.used })
    : translate("subscription.devicesUsed", {
        limit: subscription.devices.limit ?? 0,
        used: subscription.devices.used,
      });

  return (
    <div className="flex items-start justify-between gap-3">
      <div className="min-w-0 space-y-1.5">
        <p className={cn("flex items-center gap-2 text-[13px]", TONE_CLASS[tone])}>
          <span aria-hidden className={cn("size-[7px] shrink-0 rounded-full", DOT_CLASS[tone])} />
          {status}
        </p>
        <p className="text-[12.5px] text-subtle-foreground">{devices}</p>
        {subscription.lastOnlineAt ? (
          <p className="text-[12.5px] text-subtle-foreground">
            {subscription.online
              ? translate("subscription.onlineNow")
              : translate("subscription.lastOnline", {
                  when: format.relativeTime(new Date(subscription.lastOnlineAt), now),
                })}
          </p>
        ) : null}
      </div>
      <div className="shrink-0 text-right">
        <div className="font-bold text-[26px] leading-none tracking-[-0.04em]" data-numeric>
          {subscription.daysLeft}
        </div>
        <div className="mt-1 text-[12px] text-subtle-foreground">
          {translate("subscription.days", { count: subscription.daysLeft })}
        </div>
      </div>
    </div>
  );
}

/**
 * What the dashboard offers under a subscription, most useful first.
 *
 * `primaryAction` answers "what is the one control"; the dashboard has room
 * for the runner-up as well, and which of the two leads depends on the state.
 * A subscription about to lapse leads with paying for it, because that is why
 * its owner opened the page — "Connect" was the main button there until two
 * days before the end, and the way to renew was a different tab. One that is
 * out of traffic leads to where traffic is added, since neither connecting nor
 * a longer term brings it back.
 */
type HeroAction = "pay" | "connect" | "renew" | "browse" | "traffic" | "manage";

export function heroActions(subscription: AccountSubscription): HeroAction[] {
  const action = primaryAction(subscription);
  if (action !== "connect") {
    return [action, "manage"];
  }
  switch (subscription.phase) {
    case "expiring_soon":
    case "grace":
      return ["renew", "connect", "manage"];
    case "limited":
      return ["traffic", "renew"];
    case "active":
      return ["connect", "renew", "manage"];
    default:
      return ["connect", "manage"];
  }
}

/**
 * A single subscription, opened out on the dashboard.
 *
 * The days left are the headline, as large as the screen allows, because that
 * is what the customer opened the page to learn; the status and its date sit
 * right under it. Then what the subscription holds — traffic, devices, whether
 * it renews by itself — and what to do next. The whole of it fits a phone
 * screen: the device list that used to follow is one tap away on the devices
 * tile, where removing a device is no longer the loudest thing on the page.
 */
export function SubscriptionHero({
  named = true,
  renewHref = "/account/store",
  subscription,
}: {
  /** False when a tab above the card already carries the subscription's name. */
  named?: boolean;
  /** Where "Renew" leads: the customer's own plan when it is known, else the store. */
  renewHref?: string;
  subscription: AccountSubscription;
}) {
  const translate = useTranslations("account");
  const phaseLabel = usePhaseLabel();
  const formatBytes = useByteFormatter();
  const format = useFormatter();
  const now = useNow({ updateInterval: 60_000 });
  const tone = phaseTone(subscription);
  const { devices, traffic } = subscription;
  const running = primaryAction(subscription) === "connect";
  const free = devices.unlimited ? null : Math.max(0, (devices.limit ?? 0) - devices.used);

  return (
    <article className="animate-step-in space-y-5 rounded-xl border border-border bg-card p-5">
      {named ? (
        <div className="flex items-center justify-between gap-3">
          <h2 className="truncate font-semibold text-[17px] tracking-[-0.01em]">
            {subscription.label}
          </h2>
          {subscription.plan && (
            <span className="shrink-0 rounded-full bg-accent px-2.5 py-1 font-medium text-[12px] text-accent-foreground">
              {subscription.plan}
            </span>
          )}
        </div>
      ) : (
        // Under a tab that names the subscription, the plan is what is left to say.
        subscription.plan && (
          <h2 className="truncate font-semibold text-[17px] tracking-[-0.01em]">
            {subscription.plan}
          </h2>
        )
      )}

      <div className="space-y-2">
        {/* Nought days is not a headline: a subscription that is over says so
            in words below, and a large zero above it only repeated that. */}
        {(running || subscription.daysLeft > 0) && (
          <p className="flex items-baseline gap-2">
            <span className="font-bold text-[48px] leading-none tracking-[-0.045em]" data-numeric>
              {subscription.daysLeft}
            </span>
            <span className="text-[16px] text-muted-foreground">
              {translate("subscription.days", { count: subscription.daysLeft })}
            </span>
          </p>
        )}
        <p className={cn("flex items-center gap-2 font-medium text-[14px]", TONE_CLASS[tone])}>
          <span aria-hidden className={cn("size-2 shrink-0 rounded-full", DOT_CLASS[tone])} />
          {phaseLabel(subscription)}
        </p>
        {subscription.lastOnlineAt ? (
          <p className="pl-4 text-[13px] text-muted-foreground">
            {subscription.online
              ? translate("subscription.onlineNow")
              : translate("subscription.lastOnline", {
                  when: format.relativeTime(new Date(subscription.lastOnlineAt), now),
                })}
          </p>
        ) : null}
      </div>

      <div className="space-y-2">
        <dl className="grid grid-cols-2 gap-2">
          <div className="min-w-0 space-y-2 rounded-lg bg-well px-3.5 py-3">
            <dt className="text-[12.5px] text-muted-foreground">
              {translate("commerce.specs.traffic")}
            </dt>
            <dd className="space-y-2">
              <span className="block font-semibold text-[16px] leading-tight" data-numeric>
                {formatBytes(traffic.usedBytes)}
                <span className="font-normal text-[13px] text-muted-foreground">
                  {traffic.unlimited ? "" : ` / ${formatBytes(traffic.limitBytes ?? 0)}`}
                </span>
              </span>
              {traffic.unlimited ? (
                <span className="block text-[12.5px] text-muted-foreground">
                  {translate("commerce.specs.unlimited")}
                </span>
              ) : (
                <span className="block h-1.5 overflow-hidden rounded-full bg-muted" aria-hidden>
                  <span
                    className={cn(
                      "block h-full rounded-full transition-[width] duration-700 ease-emphasis motion-reduce:transition-none",
                      traffic.percent >= 100 ? "bg-destructive" : "bg-primary",
                    )}
                    style={{ width: `${Math.min(100, traffic.percent)}%` }}
                  />
                </span>
              )}
            </dd>
          </div>
          {/* The tile is the way to the devices themselves, so the whole of it
              is the link rather than a caption inside it. */}
          <Link
            className="min-w-0 space-y-2 rounded-lg bg-well px-3.5 py-3 transition-colors hover:bg-muted"
            href="/account/devices"
          >
            <dt className="flex items-center justify-between text-[12.5px] text-muted-foreground">
              {translate("commerce.specs.devices")}
              <ChevronRight aria-hidden className="size-4 text-subtle-foreground" />
            </dt>
            <dd className="space-y-2">
              <span className="block font-semibold text-[16px] leading-tight" data-numeric>
                {devices.used}
                <span className="font-normal text-[13px] text-muted-foreground">
                  {devices.unlimited ? "" : ` / ${devices.limit ?? 0}`}
                </span>
              </span>
              <span
                className={cn(
                  "block text-[12.5px]",
                  free === 0 ? "text-warning" : "text-muted-foreground",
                )}
              >
                {free === null
                  ? translate("commerce.specs.unlimited")
                  : free === 0
                    ? translate("subscription.devicesFull")
                    : translate("subscription.devicesFree", { count: free })}
              </span>
            </dd>
          </Link>
        </dl>
        {running && <AutoRenewRow subscriptionId={subscription.id} />}
      </div>

      <HeroActions renewHref={renewHref} subscription={subscription} />
    </article>
  );
}

/** Mirrors the part of `GET /v1/account/renewal` the dashboard reads. */
type RenewalStatus = {
  available: boolean;
  subscriptions: {
    subscriptionId: string;
    supported: boolean;
    enabled: boolean;
    funding: "wallet" | "saved_method";
    state: "idle" | "scheduled" | "dunning" | "suspended";
    methodLabel: string;
  }[];
};

/**
 * Whether the subscription renews by itself, and the way to change that.
 *
 * The setting lived on a screen no phone could reach, so a customer could not
 * tell from the dashboard whether the date above was a deadline or a formality.
 * It renders nothing where automatic renewal is not offered for the plan.
 */
function AutoRenewRow({ subscriptionId }: { subscriptionId: string }) {
  const translate = useTranslations("account");
  const { data } = useSWR<RenewalStatus, ApiError>("/v1/account/renewal", fetcher, {
    revalidateOnFocus: false,
    shouldRetryOnError: false,
  });
  const renewal = data?.available
    ? data.subscriptions.find((item) => item.subscriptionId === subscriptionId)
    : undefined;
  if (!renewal?.supported) {
    return null;
  }
  const troubled = renewal.state === "dunning" || renewal.state === "suspended";
  const source =
    renewal.funding === "wallet"
      ? translate("subscription.autoRenew.wallet")
      : renewal.methodLabel || translate("subscription.autoRenew.card");
  return (
    <Link
      className="flex min-h-11 items-center gap-2.5 rounded-lg bg-well px-3.5 py-2.5 transition-colors hover:bg-muted"
      href="/account/renewal"
    >
      <RefreshCw aria-hidden className="size-4 shrink-0 text-subtle-foreground" />
      <span className="min-w-0 flex-1 text-[13.5px]">
        {translate("subscription.autoRenew.title")}
      </span>
      <span
        className={cn(
          "min-w-0 text-right text-[13px]",
          troubled
            ? "text-warning"
            : renewal.enabled
              ? "font-medium text-foreground"
              : "text-muted-foreground",
        )}
      >
        {troubled
          ? translate(`commerce.renewal.state.${renewal.state}`)
          : renewal.enabled
            ? translate("subscription.autoRenew.on", { source })
            : translate("subscription.autoRenew.off")}
      </span>
      <ChevronRight aria-hidden className="size-4 shrink-0 text-subtle-foreground" />
    </Link>
  );
}

/**
 * The dashboard's controls: the one thing to do next across the full width,
 * and the alternatives side by side under it.
 */
function HeroActions({
  renewHref,
  subscription,
}: {
  renewHref: string;
  subscription: AccountSubscription;
}) {
  const translate = useTranslations("account");
  const [primary, ...rest] = heroActions(subscription);
  const manage = `/account/subscriptions/${subscription.id}`;

  function content(action: HeroAction) {
    switch (action) {
      case "pay":
        return {
          href: `/account/orders/${subscription.pendingOrderId}`,
          icon: <Receipt aria-hidden />,
          label: translate("subscription.openOrder"),
        };
      case "connect":
        return {
          href: `${manage}/connect`,
          icon: <KeyRound aria-hidden />,
          // Somebody already connected is adding a device, not starting out.
          // The longer wording only fits the full-width button.
          label: translate(
            action === primary && subscription.devices.used > 0
              ? "subscription.connectAnother"
              : "subscription.connect",
          ),
        };
      case "renew":
        return {
          href: renewHref,
          icon: <ShoppingBag aria-hidden />,
          label: translate("subscription.renew"),
        };
      case "browse":
        return {
          href: "/account/store",
          icon: <ShoppingBag aria-hidden />,
          label: translate("subscription.browsePlans"),
        };
      case "traffic":
        return {
          href: manage,
          icon: <Gauge aria-hidden />,
          label: translate("subscription.addTraffic"),
        };
      default:
        return {
          href: manage,
          icon: <Settings aria-hidden />,
          label: translate("subscription.manageShort"),
        };
    }
  }

  const lead = content(primary);
  return (
    <div className="space-y-2">
      <Button asChild className="w-full" size="lg">
        <Link href={lead.href}>
          {lead.icon}
          {lead.label}
        </Link>
      </Button>
      <div className="flex gap-2">
        {rest.map((action) => {
          const item = content(action);
          return (
            <Button
              asChild
              className="min-w-0 flex-1 px-3"
              key={action}
              size="lg"
              variant="outline"
            >
              <Link href={item.href}>
                {item.icon}
                <span className="truncate">{item.label}</span>
              </Link>
            </Button>
          );
        })}
      </div>
    </div>
  );
}
