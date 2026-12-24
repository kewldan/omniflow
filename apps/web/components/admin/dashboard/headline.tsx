"use client";

import { Card } from "@omniflow/ui/card";
import { cn } from "@omniflow/ui/lib/utils";
import { useFormatter, useTranslations } from "next-intl";
import type { ReactNode } from "react";

import { MetricDelta, MetricSparkline, MetricTrendNote } from "@/components/admin/metric-trend";
import { byActivity, findMetric } from "@/lib/dashboard";
import { useMoney } from "@/lib/format";
import { metricPolarity } from "@/lib/metric-trends";
import type { Dashboard, Metric } from "@/lib/operations";
import { useSession } from "@/lib/session";

import { MetricLabel } from "./metric-link";

/** The four numbers the page opens with: money, live subscriptions, growth, and what is due. */
export function Headline({ data }: { data: Dashboard }) {
  const translate = useTranslations("admin.dashboard");
  const format = useFormatter();
  const { can } = useSession();
  const money = useMoney({ trimZeroFraction: true });
  const windowDays = Math.round(data.windowSeconds / 86_400);

  const [revenue, ...otherCurrencies] = byActivity(data.revenue ?? []);
  const active = findMetric(data.subscriptions, "activeEntitlements");
  const lapsed = findMetric(data.subscriptions, "lapsedEntitlements");
  const created = findMetric(data.customers, "newCustomers");
  const renewals = findMetric(data.subscriptions, "renewalsDue");

  return (
    <section
      aria-label={translate("headline.label")}
      className="grid gap-3 sm:grid-cols-2 xl:grid-cols-4"
    >
      <Tile
        definition={translate("revenueDefinition")}
        href={can("finance.read") ? "/admin/reports" : undefined}
        label={translate("headline.revenue")}
        note={
          revenue
            ? [
                translate("headline.orders", { count: revenue.orderCount }),
                ...otherCurrencies.map((line) => money(line.paidMinor, line.currency)),
              ].join(" · ")
            : translate("noRevenue")
        }
        format={revenue && ((value) => money(value, revenue.currency))}
        metric={revenue && { key: "paidMinor", series: revenue.paidSeries }}
        value={revenue ? money(revenue.paidMinor, revenue.currency) : "—"}
      >
        {revenue?.previousPaidMinor !== undefined && (
          <MetricDelta
            format={(value) => money(value, revenue.currency)}
            polarity={metricPolarity("paidMinor")}
            previous={revenue.previousPaidMinor}
            value={revenue.paidMinor}
            windowDays={windowDays}
          />
        )}
      </Tile>
      {active && (
        <Tile
          definition={translate(`definitions.${active.definition}`)}
          href="/admin/customers?segment=active"
          label={translate("headline.activeSubscriptions")}
          note={lapsed ? translate("headline.lapsed", { count: lapsed.value }) : undefined}
          value={format.number(active.value)}
        />
      )}
      {created && (
        <Tile
          definition={translate(`definitions.${created.definition}`)}
          href="/admin/customers"
          label={translate("headline.newCustomers")}
          metric={created}
          value={format.number(created.value)}
        >
          {created.comparison !== undefined && (
            <MetricDelta
              polarity={metricPolarity(created.key)}
              previous={created.comparison}
              value={created.value}
              windowDays={windowDays}
            />
          )}
        </Tile>
      )}
      {renewals && (
        <Tile
          definition={translate(`definitions.${renewals.definition}`)}
          label={translate("headline.renewalsDue")}
          metric={renewals}
          value={format.number(renewals.value)}
        />
      )}
    </section>
  );
}

function Tile({
  children,
  definition,
  format,
  href,
  label,
  metric,
  note,
  value,
}: {
  /** The change against the previous period, beside the number. */
  children?: ReactNode;
  definition: string;
  /** Formats the series, for a measure that is not a plain count. */
  format?: (value: number) => string;
  href?: string;
  label: string;
  /** Draws the metric's series and the note about its shape. */
  metric?: Pick<Metric, "key" | "series" | "seriesKind">;
  note?: string;
  value: string;
}) {
  const series = metric?.series ?? [];
  const kind = metric?.seriesKind ?? "history";
  return (
    <Card
      className={cn(
        "relative flex min-w-0 flex-col p-4",
        href && "transition-colors hover:border-foreground/25",
      )}
    >
      <h2 className="font-medium text-[13px] text-muted-foreground">
        <MetricLabel definition={definition} href={href}>
          {label}
        </MetricLabel>
      </h2>
      <p className="mt-1.5 flex flex-wrap items-center gap-x-2.5 gap-y-1">
        <span className="font-semibold text-[28px] tabular-nums leading-tight tracking-tight">
          {value}
        </span>
        {children}
      </p>
      {note && <p className="mt-1.5 text-muted-foreground text-xs">{note}</p>}
      {metric && series.length > 1 && (
        <div className="mt-auto pt-3">
          <MetricSparkline format={format} kind={kind} series={series} />
          <MetricTrendNote
            className="mt-1.5"
            kind={kind}
            polarity={metricPolarity(metric.key)}
            series={series}
          />
        </div>
      )}
    </Card>
  );
}
