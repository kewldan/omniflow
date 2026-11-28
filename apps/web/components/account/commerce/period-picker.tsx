"use client";

import { Button } from "@omniflow/ui/button";
import { Input } from "@omniflow/ui/input";
import { Label } from "@omniflow/ui/label";
import { cn } from "@omniflow/ui/lib/utils";
import { useTranslations } from "next-intl";
import { useId, useState } from "react";

import { useMoney } from "@/lib/format";
import { currencyExponent } from "@/lib/money";

import { ownPeriodDays, periodSaving, SAVING_SHOWN } from "./periods";
import { periodNameOf } from "./plan-card";
import type { CheckoutView, Money } from "./types";

const OWN = "own";
const CUSTOM = "custom";

/** How many months a named period is, for the "a month" reading of its price. */
const MONTHS: Record<string, number> = { half_year: 6, quarter: 3, year: 12 };

/** Rounds to a whole unit of the currency: "≈ 266 ₽ a month" has no use for kopecks. */
function wholeUnits(minor: number, currency: string): number {
  const unit = 10 ** currencyExponent(currency);
  return Math.round(minor / unit) * unit;
}

/**
 * The billing period for this checkout: the plan's own, one of its further
 * periods, or a number of days priced by the day.
 *
 * Every period is on screen at once, each with what it costs and what it saves,
 * because how long to pay for is the one decision a renewal asks for — it used
 * to sit behind a dropdown that showed a single line until opened. The server
 * prices whatever is chosen and refuses a period the plan does not sell here,
 * so the bounds shown are guidance rather than the check.
 */
export function PeriodPicker({
  checkout,
  disabled,
  onChange,
}: {
  checkout: CheckoutView;
  disabled: boolean;
  onChange: (body: Record<string, unknown>) => void;
}) {
  const translate = useTranslations("account.periodPicker");
  const names = useTranslations("account.commerce.switcher.name");
  const money = useMoney({ trimZeroFraction: true });
  const group = useId();
  const daysId = useId();
  const periods = checkout.periods;
  const chosen = checkout.periodDays ?? 0;
  const listed = periods?.choices.some((choice) => choice.days === chosen) ?? false;
  const [mode, setMode] = useState(chosen === 0 ? OWN : listed ? String(chosen) : CUSTOM);
  const [days, setDays] = useState(chosen > 0 && !listed ? String(chosen) : "");

  if (!periods || (periods.choices.length === 0 && !periods.custom)) {
    return null;
  }
  const custom = periods.custom;
  // The plan's own period is one of the options like the others — its length
  // and its price. Longer ones say how much they save on it per day, which is
  // the reason to pick one; the rule is shared with the store card's switcher
  // (`periods.ts`).
  const ownDays = ownPeriodDays(checkout.plan.durationSeconds);
  const options: { value: string; days: number; price: Money; best?: boolean }[] = [
    { days: ownDays, price: checkout.plan.price, value: OWN },
    ...periods.choices.map((choice) => ({
      best: choice.highlighted,
      days: choice.days,
      price: choice.price,
      value: String(choice.days),
    })),
  ];

  return (
    <fieldset className="space-y-2">
      <legend className="px-1 pb-2 font-semibold text-[13px] text-muted-foreground">
        {translate("label")}
      </legend>
      {options.map((option) => {
        const name = periodNameOf(option.days);
        const percent =
          option.value === OWN ? 0 : periodSaving(checkout.plan, option.days, option.price);
        const months = name ? MONTHS[name] : undefined;
        return (
          <label
            className={cn(
              "flex min-h-14 cursor-pointer items-center gap-3 rounded-lg border border-border bg-card px-4 py-3 transition-colors",
              "has-[:checked]:border-primary has-[:checked]:bg-accent/40",
              "has-[:focus-visible]:outline-2 has-[:focus-visible]:outline-ring has-[:focus-visible]:outline-offset-2",
              disabled && "opacity-70",
            )}
            key={option.value}
          >
            {/* Visually hidden: the card around it is what the customer taps. */}
            <input
              checked={mode === option.value}
              className="sr-only"
              disabled={disabled}
              name={group}
              onChange={() => {
                setMode(option.value);
                onChange({ periodDays: option.value === OWN ? 0 : option.days });
              }}
              type="radio"
              value={option.value}
            />
            <span className="min-w-0 flex-1">
              <span className="flex flex-wrap items-center gap-x-2 gap-y-1">
                <span className="font-semibold text-[15px]">
                  {name ? names(name) : names("days", { count: option.days })}
                </span>
                {percent >= SAVING_SHOWN && (
                  // Outlined on the card's own ground: on a tint of itself the
                  // green fell to 4:1 in the light theme, and on the selected
                  // card's tint it sat just under what text this small needs.
                  <span className="rounded-full border border-success/40 bg-card px-2 py-px font-medium text-[11.5px] text-success">
                    −{percent}%
                  </span>
                )}
                {option.best && (
                  <span className="rounded-full bg-accent px-2 py-0.5 font-medium text-[11.5px] text-accent-foreground">
                    {translate("best")}
                  </span>
                )}
              </span>
              {/* A reading of the price the server set, not a price: the quote
                  below is still the only total. */}
              {months && (
                <span className="mt-0.5 block text-[12.5px] text-muted-foreground">
                  {translate("perMonth", {
                    price: money(
                      wholeUnits(option.price.amountMinor / months, option.price.currency),
                      option.price.currency,
                    ),
                  })}
                </span>
              )}
            </span>
            <span className="shrink-0 font-semibold text-[15px]" data-numeric>
              {money(option.price.amountMinor, option.price.currency)}
            </span>
          </label>
        );
      })}
      {custom && (
        <label
          className={cn(
            "flex min-h-12 cursor-pointer items-center gap-3 rounded-lg border border-border bg-card px-4 py-3 transition-colors",
            "has-[:checked]:border-primary has-[:checked]:bg-accent/40",
            "has-[:focus-visible]:outline-2 has-[:focus-visible]:outline-ring has-[:focus-visible]:outline-offset-2",
          )}
        >
          <input
            checked={mode === CUSTOM}
            className="sr-only"
            disabled={disabled}
            name={group}
            onChange={() => setMode(CUSTOM)}
            type="radio"
            value={CUSTOM}
          />
          <span className="flex-1 font-medium text-[14px]">{translate("custom")}</span>
          <span className="shrink-0 text-[12.5px] text-muted-foreground">
            {translate("perDay", {
              price: money(custom.pricePerDay.amountMinor, custom.pricePerDay.currency),
            })}
          </span>
        </label>
      )}
      {mode === CUSTOM && custom && (
        <div className="flex items-end gap-2 px-1 pt-1">
          <div className="flex flex-1 flex-col gap-1.5">
            <Label htmlFor={daysId}>
              {translate("days", { max: custom.maxDays, min: custom.minDays })}
            </Label>
            <Input
              id={daysId}
              inputMode="numeric"
              onChange={(event) => setDays(event.target.value)}
              value={days}
            />
          </div>
          <Button
            disabled={disabled || !/^\d+$/.test(days.trim())}
            onClick={() => onChange({ periodDays: Number(days.trim()) })}
            type="button"
            variant="outline"
          >
            {translate("apply")}
          </Button>
        </div>
      )}
    </fieldset>
  );
}
