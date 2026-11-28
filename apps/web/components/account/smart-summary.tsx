"use client";

import { ChevronRight, Globe, Route, ShieldCheck, Zap } from "lucide-react";
import Link from "next/link";
import { useTranslations } from "next-intl";
import type { ReactNode } from "react";
import useSWR from "swr";

import { SmartSubscriptionEntry } from "@/components/account/smart-subscription-entry";
import { type ApiError, fetcher } from "@/lib/api";
import { useSmartEnabled } from "@/lib/smart-enabled";

/**
 * The part of the smart subscription's view the dashboard reads. Declared here
 * rather than imported so the dashboard does not load the whole screen to print
 * four lines of it.
 */
type Summary = {
  servers: { countries: { code: string; servers: { id: string; name: string }[] }[] };
  preferences: {
    hiddenCountries: string[];
    autoExcluded: string[];
    toggles: Record<string, boolean>;
    pinned: string;
    whitelistMode: boolean;
  };
  rules: {
    id: string;
    kind: string;
    name: string;
    action: "direct" | "proxy" | "block";
    mode: "locked" | "on" | "off" | "disabled";
  }[];
  whitelistMode: boolean;
};

/** How many of the service's rules the dashboard names before it stops. */
const RULES_SHOWN = 2;

/**
 * What the customer's VPN is set to do, on the dashboard.
 *
 * The way into the smart subscription used to be a card that described the
 * screen behind it. This says what that screen currently holds instead — which
 * server the app picks, what goes around the VPN — so the customer reads the
 * result without opening it, and each line leads to the place that changes it.
 */
export function SmartSummary({
  provisioned,
  subscriptionId,
}: {
  provisioned: boolean;
  subscriptionId: string;
}) {
  const translate = useTranslations("account.smart");
  const enabled = useSmartEnabled();
  const { data, error } = useSWR<Summary, ApiError>(
    enabled && provisioned ? `/v1/account/subscriptions/${subscriptionId}/smart` : null,
    fetcher,
    { revalidateOnFocus: false, shouldRetryOnError: false },
  );

  if (!enabled || !provisioned) {
    return null;
  }
  // The server list comes from Remnawave and can be briefly unavailable. The
  // plain way in still works then, and says nothing that might be untrue.
  if (error || !data) {
    return error ? (
      <SmartSubscriptionEntry provisioned={provisioned} subscriptionId={subscriptionId} />
    ) : (
      <div aria-hidden className="h-[188px] rounded-xl border border-border bg-card" />
    );
  }

  const base = `/account/subscriptions/${subscriptionId}/servers`;
  const { preferences } = data;
  const pinned = data.servers.countries
    .flatMap((country) => country.servers)
    .find((server) => server.id === preferences.pinned);
  const inAuto = data.servers.countries.filter(
    (country) =>
      !preferences.hiddenCountries.includes(country.code) &&
      !preferences.autoExcluded.includes(country.code),
  ).length;

  return (
    <section className="overflow-hidden rounded-xl border border-border bg-card">
      <div className="flex items-baseline justify-between gap-3 px-4 pt-3.5 pb-1">
        <h2 className="font-semibold text-[15px]">{translate("summary.title")}</h2>
        <Link
          className="font-medium text-[13px] text-accent-foreground hover:underline"
          href={base}
        >
          {translate("summary.configure")}
        </Link>
      </div>
      <ul className="divide-y divide-border">
        <Row
          href={base}
          icon={pinned ? <Globe aria-hidden /> : <Zap aria-hidden />}
          label={translate("summary.server")}
          value={
            pinned
              ? pinned.name
              : `${translate("autoTitle")} · ${translate("autoCountries", { count: inAuto })}`
          }
        />
        {data.rules.slice(0, RULES_SHOWN).map((rule) => {
          const on = rule.mode === "locked" || (preferences.toggles[rule.id] ?? rule.mode === "on");
          return (
            <Row
              href={`${base}?tab=routes`}
              icon={<Route aria-hidden />}
              key={rule.id}
              label={
                rule.name || (rule.kind === "domains" ? "" : translate(`builtin.${rule.kind}.name`))
              }
              muted={!on}
              value={translate(on ? `summary.${rule.action}` : "summary.off")}
            />
          );
        })}
        {data.whitelistMode && (
          <Row
            href={base}
            icon={<ShieldCheck aria-hidden />}
            label={translate("whitelistModeTitle")}
            muted={!preferences.whitelistMode}
            value={translate(preferences.whitelistMode ? "summary.on" : "summary.off")}
          />
        )}
      </ul>
    </section>
  );
}

function Row({
  href,
  icon,
  label,
  muted = false,
  value,
}: {
  href: string;
  icon: ReactNode;
  label: string;
  muted?: boolean;
  value: string;
}) {
  return (
    <li>
      <Link
        className="flex min-h-11 items-center gap-3 px-4 py-2.5 transition-colors hover:bg-well"
        href={href}
      >
        <span className="shrink-0 text-subtle-foreground [&_svg]:size-[17px]">{icon}</span>
        <span className="min-w-0 flex-1 truncate text-[14px]">{label}</span>
        <span
          className={
            muted
              ? "shrink-0 text-[13px] text-subtle-foreground"
              : "shrink-0 font-medium text-[13px]"
          }
        >
          {value}
        </span>
        <ChevronRight aria-hidden className="size-4 shrink-0 text-subtle-foreground" />
      </Link>
    </li>
  );
}
