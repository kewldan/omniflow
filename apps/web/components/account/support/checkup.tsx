"use client";

import { Button } from "@omniflow/ui/button";
import { cn } from "@omniflow/ui/lib/utils";
import { CalendarClock, Server, Smartphone, Wifi } from "lucide-react";
import Link from "next/link";
import { useFormatter, useNow, useTranslations } from "next-intl";
import { type ReactNode, useEffect } from "react";
import useSWR from "swr";

import { useRenewHref } from "@/components/account/commerce/renew-href";
import {
  type AccountSubscription,
  heroActions,
  phaseTone,
  primaryAction,
  usePhaseLabel,
} from "@/components/account/subscription-card";
import { type ApiError, fetcher } from "@/lib/api";
import { useSelectedSubscription } from "@/lib/selected-subscription";
import { useSmartEnabled } from "@/lib/smart-enabled";

type Overview = {
  subscriptions: AccountSubscription[];
  /** Present only while maintenance or an incident is active. */
  notice?: { active: boolean; message?: string };
  /** Remnawave could not be reached, so usage figures may be stale. */
  degraded: boolean;
};

/** The part of the smart subscription's view this reads: which servers answer. */
type Servers = {
  servers: { countries: { servers: { name: string; down: boolean }[] }[] };
};

type Tone = "ok" | "warn" | "bad" | "info";

type Finding = {
  icon: ReactNode;
  tone: Tone;
  text: string;
  action?: { href: string; label: string };
};

const DOT: Record<Tone, string> = {
  bad: "bg-destructive",
  info: "bg-muted-foreground",
  ok: "bg-success",
  warn: "bg-warning",
};

/**
 * What the panel can already tell about why the VPN might not be working.
 *
 * Most people open support with one question, and the answer to it is often
 * on the customer's own record: the subscription lapsed, the traffic ran out,
 * every device place is taken, a server is down, there is maintenance. The
 * desk used to learn that by asking. This reads the same facts the dashboard
 * shows and says which of them is wrong, with the control that fixes it, before
 * anything is written.
 *
 * It claims only what it has. With nothing wrong it says the customer's side is
 * in order, not that the VPN works — the panel cannot see their network. A
 * server list it could not read is a line left out, not a line that says "fine".
 */
export function Checkup({ onVerdict }: { onVerdict?: (verdict: "ok" | "warn" | "bad") => void }) {
  const translate = useTranslations("account");
  const phaseLabel = usePhaseLabel();
  const format = useFormatter();
  const now = useNow({ updateInterval: 60_000 });
  const { data: overview } = useSWR<Overview, ApiError>("/v1/account/overview", fetcher);
  const [selected] = useSelectedSubscription();
  const subscription =
    overview?.subscriptions.find((item) => item.id === selected) ?? overview?.subscriptions[0];
  const several = (overview?.subscriptions.length ?? 0) > 1;

  const smart = useSmartEnabled();
  const { data: servers } = useSWR<Servers, ApiError>(
    smart && subscription?.provisioned
      ? `/v1/account/subscriptions/${subscription.id}/smart`
      : null,
    fetcher,
    { revalidateOnFocus: false, shouldRetryOnError: false },
  );
  const renewHref = useRenewHref(subscription ?? PLACEHOLDER, several);

  if (!overview) {
    return <div aria-hidden className="h-44 rounded-xl border border-border bg-card" />;
  }

  const findings: Finding[] = [];
  const all = servers?.servers.countries.flatMap((country) => country.servers) ?? [];
  const down = all.filter((server) => server.down);
  if (overview.notice?.active) {
    findings.push({
      icon: <Server aria-hidden />,
      text: overview.notice.message || translate("support.check.maintenance"),
      tone: "warn",
    });
  } else if (all.length > 0) {
    findings.push({
      icon: <Server aria-hidden />,
      text:
        down.length > 0
          ? translate("support.check.serversDown", {
              count: down.length,
              names: down
                .slice(0, 3)
                .map((server) => server.name)
                .join(", "),
              total: all.length,
            })
          : translate("support.check.serversUp", { count: all.length }),
      tone: down.length > 0 ? "warn" : "ok",
    });
  }

  if (!subscription) {
    findings.push({
      action: { href: "/account/store", label: translate("subscription.browsePlans") },
      icon: <CalendarClock aria-hidden />,
      text: translate("dashboard.empty"),
      tone: "bad",
    });
  } else {
    const manage = `/account/subscriptions/${subscription.id}`;
    const lead = heroActions(subscription)[0];
    const fix: Record<string, { href: string; label: string } | undefined> = {
      browse: { href: "/account/store", label: translate("subscription.browsePlans") },
      pay: {
        href: `/account/orders/${subscription.pendingOrderId}`,
        label: translate("subscription.openOrder"),
      },
      renew: { href: renewHref, label: translate("subscription.renew") },
      traffic: { href: manage, label: translate("subscription.addTraffic") },
    };
    findings.push({
      action: fix[lead],
      icon: <CalendarClock aria-hidden />,
      text: phaseLabel(subscription).trim(),
      tone: phaseTone(subscription),
    });

    if (primaryAction(subscription) === "connect") {
      const { devices } = subscription;
      const full = !devices.unlimited && devices.used >= (devices.limit ?? 0);
      findings.push(
        devices.used === 0
          ? {
              action: { href: `${manage}/connect`, label: translate("subscription.connect") },
              icon: <Smartphone aria-hidden />,
              text: translate("support.check.noDevices"),
              tone: "info",
            }
          : {
              action: full
                ? { href: "/account/devices", label: translate("support.check.freePlace") }
                : undefined,
              icon: <Smartphone aria-hidden />,
              text: full
                ? translate("support.check.devicesFull", {
                    limit: devices.limit ?? 0,
                  })
                : devices.unlimited
                  ? translate("subscription.devicesUnlimited", { used: devices.used })
                  : translate("subscription.devicesUsed", {
                      limit: devices.limit ?? 0,
                      used: devices.used,
                    }),
              tone: full ? "warn" : "ok",
            },
      );
      // Stale figures would make this line a guess; it is left out then.
      if (!overview.degraded) {
        findings.push({
          icon: <Wifi aria-hidden />,
          text: subscription.online
            ? translate("subscription.onlineNow")
            : subscription.lastOnlineAt
              ? translate("subscription.lastOnline", {
                  when: format.relativeTime(new Date(subscription.lastOnlineAt), now),
                })
              : translate("support.check.neverOnline"),
          tone: subscription.online ? "ok" : "info",
        });
      }
    }
  }

  const worst: Tone = findings.some((finding) => finding.tone === "bad")
    ? "bad"
    : findings.some((finding) => finding.tone === "warn")
      ? "warn"
      : "ok";

  return (
    <section className="space-y-4 rounded-xl border border-border bg-card p-4">
      <Verdict onVerdict={onVerdict} value={worst} />
      <div className="space-y-1">
        <h2 className="font-semibold text-[17px] leading-snug tracking-[-0.01em]">
          {translate(`support.check.title.${worst}`)}
        </h2>
        <p className="text-[12.5px] text-muted-foreground leading-relaxed">
          {several && subscription ? `${subscription.label} · ` : ""}
          {translate(`support.check.hint.${worst}`)}
        </p>
      </div>
      <ul className="divide-y divide-border">
        {findings.map((finding) => (
          <li className="flex min-h-11 items-center gap-3 py-2.5" key={finding.text}>
            <span aria-hidden className={cn("size-2 shrink-0 rounded-full", DOT[finding.tone])} />
            <span className="shrink-0 text-subtle-foreground [&_svg]:size-[17px]">
              {finding.icon}
            </span>
            <span className="min-w-0 flex-1 text-[13.5px] leading-snug">{finding.text}</span>
            {finding.action && (
              // The fix for what is actually wrong is the page's main control;
              // any other action is one of several.
              <Button
                asChild
                className="shrink-0"
                size="sm"
                variant={finding.tone === "bad" ? "default" : "outline"}
              >
                <Link href={finding.action.href}>{finding.action.label}</Link>
              </Button>
            )}
          </li>
        ))}
      </ul>
    </section>
  );
}

/**
 * Tells the page what was found, once it is known and whenever it changes, so
 * the page can decide which of its own controls leads.
 */
function Verdict({
  onVerdict,
  value,
}: {
  onVerdict?: (verdict: "ok" | "warn" | "bad") => void;
  value: Tone;
}) {
  useEffect(() => {
    onVerdict?.(value === "info" ? "ok" : value);
  }, [onVerdict, value]);
  return null;
}

/** Stands in while the overview loads, so the renew link's hook has something to read. */
const PLACEHOLDER = { id: "", plan: "" } as AccountSubscription;
