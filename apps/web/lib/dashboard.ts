import type { AttentionItem, Metric, RevenueLine, SeriesPoint } from "./operations";

/** Past this many days a bar per day is too thin to read, so the chart goes by week. */
export const kDailyChartLimit = 100;

/**
 * The series as a chart draws it: by day, or summed into weeks for a
 * long period. Weeks are cut from the newest day back, so the last bar is
 * always a full week; a short remainder at the start is a bar of its own, and
 * the bars still add up to the period's total.
 */
export function chartBuckets(series: readonly SeriesPoint[]): {
  unit: "day" | "week";
  points: SeriesPoint[];
} {
  if (series.length <= kDailyChartLimit) {
    return { points: [...series], unit: "day" };
  }
  const points: SeriesPoint[] = [];
  for (let end = series.length; end > 0; end -= 7) {
    const week = series.slice(Math.max(0, end - 7), end);
    const first = week[0];
    if (first) {
      points.unshift({
        start: first.start,
        value: week.reduce((sum, point) => sum + point.value, 0),
      });
    }
  }
  return { points, unit: "week" };
}

/**
 * Currencies in the order the dashboard shows them, the busiest first. Amounts
 * in different currencies do not compare, so the order is by orders settled.
 */
export function byActivity(lines: readonly RevenueLine[]): RevenueLine[] {
  return [...lines].sort((left, right) => right.orderCount - left.orderCount);
}

export function findMetric(metrics: readonly Metric[], key: string): Metric | undefined {
  return metrics.find((metric) => metric.key === key);
}

/** What each menu count means on the dashboard, and where it is resolved. */
const COUNT_ITEMS: { area: string; key: string; href: string }[] = [
  { area: "support", href: "/admin/support?status=open", key: "ticketsWaiting" },
  { area: "payouts", href: "/admin/payouts", key: "pendingPayouts" },
  { area: "shop", href: "/admin/shop", key: "shopReview" },
  { area: "finance", href: "/admin/finance?tab=bedolaga", key: "paymentClaims" },
  { area: "system", href: "/admin/system", key: "applicationErrors" },
];

/**
 * Everything waiting on this operator: the dashboard's own list, and the areas
 * only the menu counts. Without the second half the dashboard could say all is
 * well beside a menu entry that says otherwise. Risk is left out because the
 * dashboard already lists its three queues one by one. Forgotten tickets are
 * among the ones waiting, so the two are never shown together.
 */
export function attentionList(
  items: readonly AttentionItem[],
  counts: Readonly<Record<string, number>>,
): AttentionItem[] {
  const hasStale = items.some((item) => item.key === "staleTickets");
  const waiting = COUNT_ITEMS.filter(
    ({ area }) => (counts[area] ?? 0) > 0 && !(area === "support" && hasStale),
  ).map(({ area, href, key }) => ({
    count: counts[area] ?? 0,
    href,
    key,
    severity: "warning" as const,
  }));
  const all = [...items, ...waiting];
  return [
    ...all.filter((item) => item.severity === "alert"),
    ...all.filter((item) => item.severity !== "alert"),
  ];
}
