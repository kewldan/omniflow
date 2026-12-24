"use client";

import { Button } from "@omniflow/ui/button";
import { Card } from "@omniflow/ui/card";
import { InfoTip } from "@omniflow/ui/info-tip";
import { cn } from "@omniflow/ui/lib/utils";
import { Skeleton } from "@omniflow/ui/skeleton";
import dynamic from "next/dynamic";
import { useTranslations } from "next-intl";
import { useState } from "react";

import { byActivity } from "@/lib/dashboard";
import { useMoney } from "@/lib/format";
import type { RevenueLine, WalletBalance } from "@/lib/operations";

/**
 * The chart arrives after the page does: a charting library is a quarter of a
 * megabyte, and every figure around it renders without one. `ssr: false`
 * because the chart measures its own container.
 */
const RevenueChart = dynamic(
  () => import("@/components/admin/revenue-chart").then((module) => module.RevenueChart),
  { loading: () => <Skeleton className="h-60 w-full" />, ssr: false },
);

/**
 * Provider money over the period, one currency at a time: two currencies on one
 * axis would compare numbers that do not compare.
 *
 * Wallet spend and refunds stand under it as figures of their own and are never
 * added to it, because balance was already counted when it was topped up.
 */
export function Revenue({
  balances,
  className,
  lines,
}: {
  balances: WalletBalance[];
  className?: string;
  lines: RevenueLine[];
}) {
  const translate = useTranslations("admin.dashboard");
  const money = useMoney({ trimZeroFraction: true });
  const ordered = byActivity(lines);
  const [chosen, setChosen] = useState<string | null>(null);
  const line = ordered.find((entry) => entry.currency === chosen) ?? ordered[0];
  // What customers hold now is theirs in every currency, so all are listed.
  const held = balances.filter((balance) => balance.totalMinor !== 0);

  return (
    <Card className={cn("flex min-w-0 flex-col gap-4 p-5", className)}>
      <div className="flex min-h-7 flex-wrap items-center justify-between gap-2">
        <h2 className="flex items-center gap-1.5 font-semibold text-[15px] tracking-tight">
          {translate("groups.revenue")}
          <InfoTip>{translate("revenueDefinition")}</InfoTip>
        </h2>
        {ordered.length > 1 && (
          <fieldset
            aria-label={translate("revenue.currency")}
            className="m-0 inline-flex min-w-0 items-center gap-0.5 rounded-lg border-0 bg-muted p-0.5"
          >
            {ordered.map((entry) => (
              <Button
                aria-pressed={entry === line}
                className={cn(
                  "h-6 px-2 text-xs",
                  entry === line
                    ? "bg-background text-foreground shadow-sm hover:bg-background"
                    : "text-muted-foreground",
                )}
                key={entry.currency}
                onClick={() => setChosen(entry.currency)}
                size="sm"
                type="button"
                variant="ghost"
              >
                {entry.currency}
              </Button>
            ))}
          </fieldset>
        )}
      </div>

      {line ? (
        <RevenueChart line={line} />
      ) : (
        <p className="flex flex-1 items-center justify-center py-12 text-muted-foreground text-sm">
          {translate("noRevenue")}
        </p>
      )}

      {(line || held.length > 0) && (
        <dl className="mt-auto flex flex-wrap gap-x-8 gap-y-3 border-border border-t pt-4">
          {line && (
            <>
              <Figure
                label={translate("revenue.paid")}
                value={money(line.paidMinor, line.currency)}
              />
              <Figure
                label={translate("revenue.wallet")}
                value={money(line.walletMinor, line.currency)}
              />
              <Figure
                label={translate("revenue.refunded")}
                value={money(line.refundedMinor, line.currency)}
              />
            </>
          )}
          {held.length > 0 && (
            <Figure
              hint={translate("wallets.description")}
              label={translate("wallets.title")}
              value={held.map((entry) => money(entry.totalMinor, entry.currency)).join(" · ")}
            />
          )}
        </dl>
      )}
    </Card>
  );
}

function Figure({ hint, label, value }: { hint?: string; label: string; value: string }) {
  return (
    <div className="flex flex-col gap-0.5">
      <dt className="flex items-center gap-1.5 text-muted-foreground text-xs">
        {label}
        {hint && <InfoTip>{hint}</InfoTip>}
      </dt>
      <dd className="font-semibold text-sm tabular-nums">{value}</dd>
    </div>
  );
}
