"use client";

import { Card } from "@omniflow/ui/card";
import { cn } from "@omniflow/ui/lib/utils";
import { Skeleton } from "@omniflow/ui/skeleton";
import { ArrowRight, CircleCheck } from "lucide-react";
import Link from "next/link";
import { useFormatter, useTranslations } from "next-intl";
import useSWR from "swr";

import { type ApiError, fetcher } from "@/lib/api";
import { attentionList } from "@/lib/dashboard";
import { useElapsed } from "@/lib/format";
import type { AttentionItem } from "@/lib/operations";

/**
 * What needs somebody to act, alerts first, or one line saying nothing does.
 *
 * Each entry opens the ordinary panel surface that resolves it, so the fix goes
 * through the usual confirmation and audit rather than around it.
 */
export function Attention({ className, items }: { className?: string; items: AttentionItem[] }) {
  const translate = useTranslations("admin.dashboard");
  const format = useFormatter();
  const elapsed = useElapsed();
  // The same request the menu makes, so the two are one answer.
  const { data: counts, error } = useSWR<Record<string, number>, ApiError>(
    "/v1/panel/overview/navigation-counts",
    fetcher,
  );
  const list = attentionList(items, counts ?? {});

  return (
    <Card className={cn("flex flex-col p-5", className)}>
      <h2 className="font-semibold text-[15px] tracking-tight">{translate("attention")}</h2>
      {list.length > 0 ? (
        <ul className="-mx-2 mt-3 flex flex-col">
          {list.map((item) => (
            <li key={item.key}>
              <Link
                className="flex items-center gap-3 rounded-md px-2 py-2 text-sm transition-colors hover:bg-muted focus-visible:outline-2 focus-visible:outline-ring"
                href={item.href}
              >
                <span
                  aria-hidden
                  className={cn(
                    "size-2 shrink-0 rounded-full",
                    item.severity === "alert" ? "bg-destructive" : "bg-warning",
                  )}
                />
                <span className="min-w-0 flex-1">
                  {item.severity === "alert" && (
                    <span className="sr-only">{translate("severity.alert")}: </span>
                  )}
                  {translate(`attentionItems.${item.key}`)}
                </span>
                <span className="font-semibold tabular-nums">
                  {item.key === "outboxLag" ? elapsed(item.count) : format.number(item.count)}
                </span>
                <ArrowRight aria-hidden className="size-3.5 shrink-0 text-muted-foreground" />
              </Link>
            </li>
          ))}
        </ul>
      ) : counts || error ? (
        <p className="mt-3 flex items-center gap-2 text-muted-foreground text-sm">
          <CircleCheck aria-hidden className="size-4 shrink-0 text-success" />
          {translate("calm")}
        </p>
      ) : (
        <Skeleton className="mt-3 h-6 w-40" />
      )}
    </Card>
  );
}
