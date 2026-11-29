"use client";

import { useTranslations } from "next-intl";

import { useMoney } from "@/lib/format";

/**
 * How something earned from invites is written.
 *
 * A programme pays in money, in subscription days, or — where it lets the
 * customer choose — in either, so one customer's history can hold both. A day
 * reward carries no amount, and printing it as money read "0,00 ₽" beside
 * every friend who had paid. The total names whichever was earned, both when
 * both were, and a zero in the unit the programme pays in.
 */
export function useEarned(
  currency: string,
  paysDays: boolean,
): (minor: number, days?: number) => string {
  const translate = useTranslations("account.account.referrals");
  const money = useMoney({ trimZeroFraction: true });
  return (minor, days = 0) => {
    const parts = [
      minor > 0 ? money(minor, currency) : "",
      days > 0 ? translate("daysEarned", { count: days }) : "",
    ].filter(Boolean);
    if (parts.length > 0) {
      return parts.join(" + ");
    }
    return paysDays ? translate("daysEarned", { count: 0 }) : money(0, currency);
  };
}
