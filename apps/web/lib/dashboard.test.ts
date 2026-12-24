/// <reference types="bun" />
import { describe, expect, test } from "bun:test";

import { attentionList, byActivity, chartBuckets } from "./dashboard";
import type { AttentionItem } from "./operations";

const days = (count: number) =>
  Array.from({ length: count }, (_, index) => ({
    start: new Date(Date.UTC(2026, 0, 1 + index)).toISOString(),
    value: index + 1,
  }));
const total = (points: { value: number }[]) => points.reduce((sum, point) => sum + point.value, 0);

describe("chartBuckets", () => {
  test("keeps days for the periods they fit in", () => {
    for (const count of [0, 1, 7, 30, 90]) {
      const result = chartBuckets(days(count));
      expect(result.unit).toBe("day");
      expect(result.points).toHaveLength(count);
    }
  });

  test("sums a year into weeks that end with a full one and lose nothing", () => {
    const year = days(365);
    const { points, unit } = chartBuckets(year);
    expect(unit).toBe("week");
    expect(points).toHaveLength(53);
    expect(total(points)).toBe(total(year));
    expect(points.at(-1)?.value).toBe(total(year.slice(-7)));
    expect(points[0]).toEqual(year[0]);
  });
});

test("byActivity puts the currency with the most orders first", () => {
  const line = (currency: string, orderCount: number) => ({
    currency,
    orderCount,
    paidMinor: 1,
    refundedMinor: 0,
    walletMinor: 0,
  });
  expect(byActivity([line("USD", 2), line("RUB", 90)]).map((item) => item.currency)).toEqual([
    "RUB",
    "USD",
  ]);
});

describe("attentionList", () => {
  const stale: AttentionItem = {
    count: 2,
    href: "/admin/support?status=open",
    key: "staleTickets",
    severity: "warning",
  };
  const stuck: AttentionItem = {
    count: 1,
    href: "/admin/finance?tab=stuck",
    key: "stuckPayments",
    severity: "alert",
  };

  test("is empty only when the menu has nothing waiting either", () => {
    expect(attentionList([], {})).toEqual([]);
    expect(attentionList([], { support: 0, system: 0 })).toEqual([]);
    expect(attentionList([], { system: 3 }).map((item) => item.key)).toEqual(["applicationErrors"]);
  });

  test("puts alerts first", () => {
    expect(attentionList([stale, stuck], { payouts: 1 }).map((item) => item.key)).toEqual([
      "stuckPayments",
      "staleTickets",
      "pendingPayouts",
    ]);
  });

  test("does not count forgotten tickets twice", () => {
    expect(attentionList([stale], { support: 5 }).map((item) => item.key)).toEqual([
      "staleTickets",
    ]);
  });
});
