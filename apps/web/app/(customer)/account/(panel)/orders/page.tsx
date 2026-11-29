"use client";

import { Button } from "@omniflow/ui/button";
import { cn } from "@omniflow/ui/lib/utils";
import { Check, ChevronRight, Clock, LoaderCircle, TriangleAlert, Undo2, X } from "lucide-react";
import Link from "next/link";
import { useTranslations } from "next-intl";
import type { ComponentType } from "react";
import useSWRInfinite from "swr/infinite";

import { knownPhase, OrderPhaseBadge } from "@/components/account/commerce/order-status";
import { useOrderPrice, useOrderTitle } from "@/components/account/commerce/order-title";
import type { OrderPage, OrderSummary } from "@/components/account/commerce/types";
import { AccountNotice, ListSkeleton } from "@/components/account/state";
import { Timestamp } from "@/components/intl/timestamp";
import { type ApiError, fetcher, toQuery } from "@/lib/api";
import { useMoney } from "@/lib/format";

/**
 * Everything the customer has ever ordered.
 *
 * The history is cursor-paginated on the pair the list is ordered by, so a
 * payment that settles between two pages cannot make a row appear twice or drop
 * one out of sight. Pages accumulate rather than replacing one another: this is
 * a history someone scrolls back through, and a numbered pager would make
 * "further back" feel like navigation away from what they were reading.
 */
export default function OrdersPage() {
  const translate = useTranslations("account.commerce");
  const { data, error, isLoading, isValidating, setSize, size } = useSWRInfinite<
    OrderPage,
    ApiError
  >((index, previous) => {
    if (index > 0 && !previous?.nextCursor) {
      return null;
    }
    return `/v1/account/orders${toQuery({
      cursor: index === 0 ? undefined : previous?.nextCursor,
      cursorId: index === 0 ? undefined : previous?.nextCursorId,
      limit: 20,
    })}`;
  }, fetcher);

  if (isLoading) {
    return <ListSkeleton />;
  }
  if (error) {
    return (
      <AccountNotice
        description={translate("store.errorDescription")}
        title={translate("store.error")}
        variant="danger"
      />
    );
  }

  const pages = data ?? [];
  const orders = pages.flatMap((page) => page.items);
  // The last page having a cursor is the server's own statement that more exist.
  // Comparing counts to a page size would be this panel guessing at the API's
  // limit, which it does not set and cannot see.
  const more = Boolean(pages[pages.length - 1]?.nextCursor);

  if (orders.length === 0) {
    return (
      <AccountNotice
        action={
          <Button asChild>
            <Link href="/account/store">{translate("checkout.browse")}</Link>
          </Button>
        }
        description={translate("orders.emptyDescription")}
        title={translate("orders.empty")}
      />
    );
  }

  return (
    <div className="space-y-4">
      <ul
        aria-busy={isValidating}
        className="divide-y divide-border overflow-hidden rounded-xl border border-border bg-card"
      >
        {orders.map((order) => (
          <li key={order.id}>
            <OrderRow order={order} />
          </li>
        ))}
      </ul>
      {more && (
        <Button
          className="w-full"
          disabled={isValidating}
          onClick={() => setSize(size + 1)}
          size="lg"
          variant="outline"
        >
          {translate("actions.loadMore")}
        </Button>
      )}
    </div>
  );
}

/** How a phase is drawn at the head of a row: its mark and its tint. */
const MARKS: Record<string, [ComponentType<{ className?: string }>, string]> = {
  awaiting_action: [Clock, "bg-warning/15 text-warning"],
  cancelled: [X, "bg-muted text-muted-foreground"],
  completed: [Check, "bg-success/12 text-success"],
  expired: [X, "bg-muted text-muted-foreground"],
  failed: [TriangleAlert, "bg-destructive/12 text-destructive"],
  pending: [Clock, "bg-warning/15 text-warning"],
  provisioning: [LoaderCircle, "bg-info/12 text-info"],
  refunded: [Undo2, "bg-muted text-muted-foreground"],
  succeeded: [LoaderCircle, "bg-info/12 text-info"],
  unknown: [LoaderCircle, "bg-muted text-muted-foreground"],
};

/** Phases in which the order never became a purchase. */
const LAPSED = ["cancelled", "expired"];

/**
 * One order as a row: what it was, which plan, when, and what it cost.
 *
 * Nearly every order in a history is finished, so a finished one carries no
 * label — a tick is enough — and the label is kept for the rows that differ:
 * one still to be paid, one that lapsed, one refunded. The figure is the
 * order's price after its discount; an order that lapsed keeps it, struck
 * through, because nothing was charged.
 */
function OrderRow({ order }: { order: OrderSummary }) {
  const translate = useTranslations("account.commerce");
  const title = useOrderTitle();
  const price = useOrderPrice();
  const money = useMoney({ trimZeroFraction: true });
  const phase = knownPhase(order.phase);
  const [Mark, tint] = MARKS[phase] ?? MARKS.unknown;
  const lapsed = LAPSED.includes(phase);
  const recent = Date.now() - Date.parse(order.createdAt) < 7 * 86_400_000;

  return (
    <Link
      className="flex min-h-[64px] items-center gap-3 px-4 py-3 transition-colors hover:bg-accent focus-visible:bg-accent focus-visible:outline-2 focus-visible:outline-ring focus-visible:-outline-offset-2"
      href={`/account/orders/${order.id}`}
    >
      <span
        aria-hidden
        className={cn("grid size-9 shrink-0 place-items-center rounded-full", tint)}
      >
        <Mark className="size-4" />
      </span>
      <span className="min-w-0 flex-1">
        <span
          className={cn(
            "block truncate font-medium text-[14px] leading-snug",
            lapsed && "text-muted-foreground",
          )}
        >
          {title(order)}
        </span>
        <span className="mt-0.5 block text-[12px] text-subtle-foreground leading-snug">
          {order.plan}
          {" · "}
          {/* "3 days ago" for a recent one; an older one is found by its day,
              and the time of day is on the order's own page. */}
          <Timestamp mode={recent ? "auto" : "date"} value={order.createdAt} />
        </span>
        {order.refundedMinor > 0 && (
          <span className="mt-0.5 block text-[12px] text-warning leading-snug">
            {translate("orders.refunded", {
              amount: money(order.refundedMinor, order.currency),
            })}
          </span>
        )}
      </span>
      <span className="flex shrink-0 flex-col items-end gap-1">
        {price(order) && (
          <span
            className={cn(
              "font-semibold text-[14px]",
              lapsed && "font-medium text-muted-foreground line-through",
            )}
            data-numeric
          >
            {price(order)}
          </span>
        )}
        {phase !== "completed" && <OrderPhaseBadge phase={order.phase} />}
      </span>
      <ChevronRight aria-hidden className="size-4 shrink-0 text-subtle-foreground" />
    </Link>
  );
}
