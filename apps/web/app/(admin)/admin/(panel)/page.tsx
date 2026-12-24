"use client";

import { Badge } from "@omniflow/ui/badge";
import { Button } from "@omniflow/ui/button";
import { Card, CardContent } from "@omniflow/ui/card";
import { Skeleton } from "@omniflow/ui/skeleton";
import { usePathname, useRouter, useSearchParams } from "next/navigation";
import { useFormatter, useTranslations } from "next-intl";
import useSWR from "swr";

import { Attention } from "@/components/admin/dashboard/attention";
import { Breakdown } from "@/components/admin/dashboard/breakdown";
import { Headline } from "@/components/admin/dashboard/headline";
import { Revenue } from "@/components/admin/dashboard/revenue";
import { PageHeader } from "@/components/admin/resource-table";
import { SmartSubscriptionCard } from "@/components/admin/smart-subscription-card";
import { StateNotice } from "@/components/admin/state-notice";
import { Timestamp } from "@/components/intl/timestamp";
import { type ApiError, fetcher } from "@/lib/api";
import { useElapsed } from "@/lib/format";
import type { Dashboard, Incident } from "@/lib/operations";
import { useSession } from "@/lib/session";

/** The periods the dashboard reads, in days; the API accepts these and no other. */
const DASHBOARD_PERIODS = [1, 7, 30, 90, 365];

/**
 * The operations dashboard, in the order an owner asks: how is business, what
 * needs me, and then the detail.
 *
 * What each number counted is one press away on its ⓘ rather than under every
 * tile, and the internal queues are on the System page: here they appear only
 * as something to act on.
 */

export default function AdminHome() {
  const translate = useTranslations("admin");
  const duration = useElapsed();
  const format = useFormatter();
  const { session, can } = useSession();
  // The period lives in the address, so a reload or a shared link reads the
  // same window.
  const search = useSearchParams();
  const router = useRouter();
  const pathname = usePathname();
  const requested = Number(search.get("days"));
  const days = DASHBOARD_PERIODS.includes(requested) ? requested : 30;

  const { data, error, isLoading, mutate } = useSWR<Dashboard, ApiError>(
    can("system.read") ? `/v1/panel/overview/dashboard?days=${days}` : null,
    fetcher,
    // A dashboard that silently ages is worse than one that is obviously stale,
    // so it refreshes when the operator returns to the tab.
    { revalidateOnFocus: true, keepPreviousData: true },
  );

  return (
    <div className="flex flex-col gap-6">
      <PageHeader
        actions={
          can("system.read") ? (
            // A set of toggle buttons rather than tabs: tabs promise panels to
            // switch between, and an axe check rightly flags triggers that
            // control none.
            <fieldset
              aria-label={translate("dashboard.period")}
              className="m-0 inline-flex min-w-0 items-center gap-0.5 rounded-lg border-0 bg-muted p-0.5"
            >
              {DASHBOARD_PERIODS.map((period) => (
                <Button
                  aria-pressed={days === period}
                  className={
                    days === period
                      ? "h-7 bg-background px-2.5 text-foreground shadow-sm hover:bg-background"
                      : "h-7 px-2.5 text-muted-foreground"
                  }
                  key={period}
                  onClick={() =>
                    router.replace(period === 30 ? pathname : `${pathname}?days=${period}`, {
                      scroll: false,
                    })
                  }
                  size="sm"
                  type="button"
                  variant="ghost"
                >
                  {translate(`dashboard.periods.${period}`)}
                </Button>
              ))}
            </fieldset>
          ) : undefined
        }
        description={translate("home.description")}
        eyebrow={translate("home.eyebrow")}
        title={translate("home.greeting", { name: session?.account.displayName ?? "" })}
      />

      {!can("system.read") ? (
        <StateNotice
          description={translate("home.noDashboardDescription")}
          title={translate("home.noDashboard")}
          variant="forbidden"
        />
      ) : error ? (
        <StateNotice
          action={
            <Button onClick={() => mutate()} size="sm" variant="outline">
              {translate("operations.retry")}
            </Button>
          }
          description={translate("operations.errorDescription")}
          title={translate("operations.error")}
          variant="danger"
        />
      ) : isLoading && !data ? (
        <div className="flex flex-col gap-3">
          <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
            {[0, 1, 2, 3].map((slot) => (
              <Skeleton className="h-32 w-full" key={slot} />
            ))}
          </div>
          <Skeleton className="h-96 w-full" />
        </div>
      ) : data ? (
        <div className="flex flex-col gap-3">
          <Headline data={data} />
          <div className="grid gap-3 lg:grid-cols-3">
            <Revenue
              balances={data.walletBalances ?? []}
              className="lg:col-span-2"
              lines={data.revenue ?? []}
            />
            <Attention className="max-lg:order-first" items={data.attention ?? []} />
          </div>
          <Breakdown data={data} />
          <SmartSubscriptionCard />
          <Incidents />
          <p className="mt-2 text-muted-foreground text-xs">
            {translate("dashboard.freshness", {
              // The dashboard is computed in the report zone the API names
              // (UTC), so its own timestamp is shown in that zone too.
              at: format.dateTime(new Date(data.generatedAt), {
                dateStyle: "medium",
                timeStyle: "short",
                timeZone: data.timezone || "UTC",
              }),
              timezone: data.timezone,
              window: duration(data.windowSeconds),
            })}
          </p>
        </div>
      ) : null}
    </div>
  );
}

/**
 * Recent maintenance activations and recoveries.
 *
 * A number that looks wrong is read differently once you can see the
 * installation was in maintenance for twenty minutes last night.
 *
 * An installation that has never engaged maintenance renders nothing at all,
 * rather than an empty card an operator learns to ignore.
 */
function Incidents() {
  const translate = useTranslations("admin.dashboard");
  const { data } = useSWR<{ items: Incident[] | null }, ApiError>(
    "/v1/panel/overview/incidents?pageSize=10",
    fetcher,
  );

  const items = data?.items ?? [];
  if (items.length === 0) {
    return null;
  }

  return (
    <section aria-labelledby="incidents-heading" className="mt-3 flex flex-col gap-3">
      <h2 className="font-semibold text-[15px] tracking-tight" id="incidents-heading">
        {translate("incidents")}
      </h2>
      <Card>
        <CardContent className="flex flex-col gap-2 pt-6">
          {items.map((incident) => (
            <div
              className="flex flex-wrap items-baseline justify-between gap-3 text-sm"
              key={incident.id}
            >
              {/* Wraps as a line of words rather than three squeezed columns,
                  which on a phone stacked the reason one word per line. */}
              <span className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1">
                <Badge variant={incident.action === "activated" ? "warning" : "success"}>
                  {translate(`incidentAction.${incident.action}`)}
                </Badge>
                <span className="text-muted-foreground">
                  {translate(`incidentSource.${incident.source}`)}
                </span>
                {/* An automatic incident's reason is the server's English
                    sentence for what the source label already says, so only an
                    operator's own words are shown. */}
                {incident.source === "manual" && incident.reason && (
                  <span className="break-words">{incident.reason}</span>
                )}
              </span>
              <span className="font-mono text-[11px] text-muted-foreground tabular-nums">
                <Timestamp value={incident.occurredAt} />
              </span>
            </div>
          ))}
        </CardContent>
      </Card>
    </section>
  );
}
