"use client";

import { Card } from "@omniflow/ui/card";
import { cn } from "@omniflow/ui/lib/utils";
import { useFormatter, useTranslations } from "next-intl";

import { MetricDelta } from "@/components/admin/metric-trend";
import { findMetric } from "@/lib/dashboard";
import { metricPolarity } from "@/lib/metric-trends";
import { type Dashboard, formatBytes, type Metric } from "@/lib/operations";

import { MetricLabel } from "./metric-link";

/**
 * Where a number leads. Every one is a question whose answer is a list; a
 * metric with no list of its own has no entry and is not a link.
 */
const METRIC_LINKS: Record<string, string> = {
  activeCustomers: "/admin/customers?status=active",
  activeEntitlements: "/admin/customers?segment=active",
  deletedCustomers: "/admin/customers?status=deleted",
  lapsedEntitlements: "/admin/customers?segment=lapsed",
  limitedEntitlements: "/admin/customers?segment=limited",
  openTickets: "/admin/support?status=open",
  paymentsFailed: "/admin/finance",
  paymentsInFlight: "/admin/finance",
  paymentsStuck: "/admin/finance?tab=stuck",
  paymentsSucceeded: "/admin/finance",
  staleTickets: "/admin/support?status=open",
  suspendedCustomers: "/admin/customers?status=suspended",
};

/** Bad news as soon as it is not zero. */
const PROBLEMS = new Set(["paymentsStuck", "staleTickets"]);

/**
 * The rest of the business in four short lists. The first line of each always
 * shows; the others appear only when there is something to count, so a zero
 * never takes the room of a number worth reading.
 */
export function Breakdown({ data }: { data: Dashboard }) {
  const windowDays = Math.round(data.windowSeconds / 86_400);
  const groups: { key: string; metrics: Metric[]; keys: string[] }[] = [
    {
      key: "subscriptions",
      keys: [
        "activeEntitlements",
        "limitedEntitlements",
        "lapsedEntitlements",
        "observedTrafficBytes",
      ],
      metrics: data.subscriptions,
    },
    {
      key: "payments",
      keys: ["paymentsSucceeded", "paymentsInFlight", "paymentsFailed", "paymentsStuck"],
      metrics: data.payments,
    },
    {
      key: "customers",
      keys: ["activeCustomers", "suspendedCustomers", "deletedCustomers"],
      metrics: data.customers,
    },
    { key: "support", keys: ["openTickets", "staleTickets"], metrics: data.support },
  ];

  return (
    <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
      {groups.map((group) => (
        <Group
          key={group.key}
          metrics={group.keys
            .map((key) => findMetric(group.metrics, key))
            .filter((metric): metric is Metric => metric !== undefined)
            .filter((metric, index) => index === 0 || metric.value !== 0)}
          name={group.key}
          windowDays={windowDays}
        />
      ))}
    </div>
  );
}

function Group({
  metrics,
  name,
  windowDays,
}: {
  metrics: Metric[];
  name: string;
  windowDays: number;
}) {
  const translate = useTranslations("admin.dashboard");
  const format = useFormatter();
  return (
    <Card className="min-w-0 p-5">
      <h2 className="font-semibold text-[15px] tracking-tight">{translate(`groups.${name}`)}</h2>
      <ul className="-mx-2 mt-2 flex flex-col">
        {metrics.map((metric) => {
          const href = METRIC_LINKS[metric.key];
          return (
            <li
              className={cn(
                "relative flex min-h-9 items-center justify-between gap-3 rounded-md px-2 py-1.5 text-sm",
                href && "transition-colors hover:bg-muted",
              )}
              key={metric.key}
            >
              <span className="min-w-0 text-muted-foreground">
                <MetricLabel definition={translate(`definitions.${metric.definition}`)} href={href}>
                  {translate(`metrics.${metric.key}`)}
                </MetricLabel>
              </span>
              <span className="flex shrink-0 items-center gap-2">
                {metric.comparison !== undefined && metric.comparison !== metric.value && (
                  <MetricDelta
                    polarity={metricPolarity(metric.key)}
                    previous={metric.comparison}
                    value={metric.value}
                    windowDays={windowDays}
                  />
                )}
                <span
                  className={cn(
                    "font-semibold tabular-nums",
                    PROBLEMS.has(metric.key) &&
                      metric.value > 0 &&
                      "text-destructive-tint-foreground",
                  )}
                >
                  {metric.key === "observedTrafficBytes"
                    ? formatBytes(metric.value)
                    : format.number(metric.value)}
                </span>
              </span>
            </li>
          );
        })}
      </ul>
    </Card>
  );
}
