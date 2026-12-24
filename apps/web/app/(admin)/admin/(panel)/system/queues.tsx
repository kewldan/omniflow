"use client";

import { Button } from "@omniflow/ui/button";
import { Card } from "@omniflow/ui/card";
import { InfoTip } from "@omniflow/ui/info-tip";
import { Skeleton } from "@omniflow/ui/skeleton";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@omniflow/ui/table";
import { useFormatter, useTranslations } from "next-intl";
import useSWR from "swr";

import { StateNotice } from "@/components/admin/state-notice";
import { type ApiError, fetcher } from "@/lib/api";
import { useElapsed } from "@/lib/format";
import type { Dashboard } from "@/lib/operations";

/**
 * Every internal queue and how much waits in it, over the last 30 days where a
 * queue is counted over a period.
 *
 * They are separate piles measured at one moment, so there is no total. The
 * dashboard names one only when it needs somebody; the full list is here.
 */
export function Queues({ active }: { active: boolean }) {
  const translate = useTranslations("admin");
  const format = useFormatter();
  const elapsed = useElapsed();
  const { data, error, mutate } = useSWR<Dashboard, ApiError>(
    active ? "/v1/panel/overview/dashboard?days=30" : null,
    fetcher,
  );

  if (error && !data) {
    return (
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
    );
  }
  if (!data) {
    return <Skeleton className="h-48 w-full" />;
  }

  return (
    <Card className="overflow-x-auto">
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>{translate("dashboard.queues.name")}</TableHead>
            <TableHead className="text-right">{translate("dashboard.queues.waiting")}</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {data.operations.map((metric) => (
            <TableRow key={metric.key}>
              <TableCell>
                <span className="flex items-center gap-1.5">
                  {translate(`dashboard.metrics.${metric.key}`)}
                  <InfoTip>{translate(`dashboard.definitions.${metric.definition}`)}</InfoTip>
                </span>
              </TableCell>
              <TableCell className="text-right tabular-nums">
                {metric.key !== "outboxOldestAgeSeconds"
                  ? format.number(metric.value)
                  : metric.value === 0
                    ? "—"
                    : elapsed(metric.value)}
              </TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
    </Card>
  );
}
