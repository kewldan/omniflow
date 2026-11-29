"use client";

import { useTranslations } from "next-intl";
import { useCallback } from "react";

import { OPERATIONS, periodNameOf } from "@/components/account/commerce/plan-card";
import type { OrderSummary } from "@/components/account/commerce/types";
import { useMoney } from "@/lib/format";

/** Operations that buy time, so the period is part of what the order was. */
const TIMED = ["purchase", "extension", "renewal"];

type Order = Pick<
  OrderSummary,
  | "currency"
  | "discountMinor"
  | "imported"
  | "operation"
  | "periodDays"
  | "planKind"
  | "subtotalMinor"
>;

/**
 * What an order was, in the words its owner would use.
 *
 * "Renewal · 3 months", not the plan's name with "Renewal" in small print: a
 * customer with one plan read the same name on every row and had to open each
 * to learn which was the long one. Two kinds of order are not purchases at all
 * and say so — a trial, and a subscription brought over from another system,
 * which the history used to list as a purchase for 0.00.
 */
export function useOrderTitle(): (order: Order) => string {
  const translate = useTranslations("account.commerce");
  return useCallback(
    (order: Order) => {
      if (order.imported) {
        return translate("operationKinds.imported");
      }
      const days = order.periodDays ?? 0;
      const named = periodNameOf(days);
      const period =
        days <= 0
          ? ""
          : named
            ? translate(`switcher.name.${named}`).toLocaleLowerCase()
            : translate("period.days", { count: days });
      const kind =
        order.planKind === "trial"
          ? "trial"
          : order.operation === "renewal" || OPERATIONS.includes(order.operation)
            ? order.operation
            : "unknown";
      const what = translate(`operationKinds.${kind}`);
      return period && (kind === "trial" || TIMED.includes(order.operation))
        ? `${what} · ${period}`
        : what;
    },
    [translate],
  );
}

/**
 * What an order cost: the plan's price less its discount, both of which the
 * order records. Nothing for an imported order, which was never priced here,
 * and the word for an order that was free.
 */
export function useOrderPrice(): (order: Order) => string {
  const translate = useTranslations("account.commerce");
  const money = useMoney({ trimZeroFraction: true });
  return useCallback(
    (order: Order) => {
      if (order.imported) {
        return "";
      }
      const price = order.subtotalMinor - order.discountMinor;
      return price === 0 ? translate("order.free") : money(price, order.currency);
    },
    [money, translate],
  );
}
