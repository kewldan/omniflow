"use client";

import { ChartFigure, chartAxis, chartBarTooltip, chartColor, chartGrid } from "@omniflow/ui/chart";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@omniflow/ui/table";
import { useFormatter, useLocale, useTranslations } from "next-intl";
import { Bar, BarChart, CartesianGrid, Tooltip, XAxis, YAxis } from "recharts";

import { chartBuckets } from "@/lib/dashboard";
import { formatMoney, type RevenueLine } from "@/lib/operations";

/**
 * Provider money in one currency as a bar per day, or per week for a year.
 *
 * Only provider money is drawn. Wallet spend beside it would invite adding two
 * figures that must not be added.
 */
export function RevenueChart({ line }: { line: RevenueLine }) {
  const translate = useTranslations("admin.dashboard.revenue");
  const format = useFormatter();
  const locale = useLocale();
  const { points, unit } = chartBuckets(line.paidSeries ?? []);
  const data = points.map((point) => ({
    ...point,
    label: format.dateTime(new Date(point.start), { day: "numeric", month: "short" }),
  }));

  return (
    <ChartFigure
      empty={translate("none")}
      height={240}
      isEmpty={data.every((point) => point.value === 0)}
      table={
        <details className="text-xs">
          <summary className="w-fit cursor-pointer text-muted-foreground hover:text-foreground">
            {translate("showFigures")}
          </summary>
          <div className="mt-2 max-h-64 overflow-y-auto">
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>{translate("date")}</TableHead>
                  <TableHead className="text-right">{translate("amount")}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {data.toReversed().map((point) => (
                  <TableRow key={point.start}>
                    <TableCell>{point.label}</TableCell>
                    <TableCell className="text-right tabular-nums">
                      {formatMoney(point.value, line.currency, locale)}
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </div>
        </details>
      }
      title={
        <span className="font-normal text-muted-foreground text-xs">
          {translate(unit === "week" ? "paidByWeek" : "paidByDay")}
        </span>
      }
    >
      <BarChart data={data} margin={{ left: 0, right: 4, top: 8 }}>
        <CartesianGrid {...chartGrid} />
        {/* Keyed by the moment, not the label: a year has two of some days. */}
        <XAxis
          {...chartAxis}
          dataKey="start"
          minTickGap={28}
          tickFormatter={(start: string) =>
            format.dateTime(new Date(start), { day: "numeric", month: "short" })
          }
        />
        <YAxis
          {...chartAxis}
          tickFormatter={(value: number) =>
            formatMoney(value, line.currency, locale, { compact: true })
          }
          width={64}
        />
        <Tooltip
          {...chartBarTooltip}
          formatter={(value) => [formatMoney(Number(value), line.currency, locale), ""]}
          labelFormatter={(start) =>
            format.dateTime(new Date(String(start)), { day: "numeric", month: "long" })
          }
          separator=""
        />
        <Bar dataKey="value" fill={chartColor("chart-1")} maxBarSize={36} radius={[3, 3, 0, 0]} />
      </BarChart>
    </ChartFigure>
  );
}
