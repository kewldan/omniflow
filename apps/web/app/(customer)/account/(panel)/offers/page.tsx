"use client";

import { Button } from "@omniflow/ui/button";
import { ConfirmDialog } from "@omniflow/ui/confirm-dialog";
import { cn } from "@omniflow/ui/lib/utils";
import { toast } from "@omniflow/ui/toast";
import { Check, Clock, Gift } from "lucide-react";
import Link from "next/link";
import { useFormatter, useLocale, useNow, useTranslations } from "next-intl";
import { useState } from "react";
import useSWR from "swr";

import { AccountNotice, ListSkeleton } from "@/components/account/state";
import { type ApiError, apiFetch, fetcher } from "@/lib/api";
import { useMoney } from "@/lib/format";
import { formatMoney } from "@/lib/money";

type Offer = {
  id: string;
  title: string;
  terms: string;
  promoCode?: string;
  expiresAt: string;
  activatedAt?: string;
  /** The promotion behind it: `percent` in basis points, `fixed` in minor units. */
  kind?: string;
  value?: number;
  currency?: string;
  /** A timed offer: its discount applies only once taken, for this long. */
  activationHours?: number;
  /** Balance credited on the first take. */
  bonusMinor?: number;
  bonusCurrency?: string;
};

type OfferTaken = { activated: boolean; expiresAt: string; bonusMinor: number; currency?: string };

/** Under this, an offer's end is told as time left and not as a date. */
const SOON_MS = 48 * 3_600_000;

const OFFERS_KEY = "/v1/account/offers";

/**
 * The customer's personal offers.
 *
 * Most offers are a discount the checkout applies by itself, and for those
 * there is nothing to do here but read what was offered and go and use it.
 * The screen used to put "Take the offer" on every one, which told a customer
 * holding an automatic discount that it would not work until they pressed.
 * Taking is kept for the two offers it changes: a timed one, whose discount
 * starts only when taken, and one that pays a bonus on the first take.
 * Dropping an offer resets that discount at checkout.
 */
export default function OffersPage() {
  const translate = useTranslations("account.offers");
  const locale = useLocale();
  const { data, error, isLoading, mutate } = useSWR<{ items: Offer[] }, ApiError>(
    OFFERS_KEY,
    fetcher,
  );
  const [busy, setBusy] = useState<string | null>(null);
  const [dismissing, setDismissing] = useState<string | null>(null);

  async function take(offer: Offer) {
    setBusy(offer.id);
    try {
      const taken = await apiFetch<OfferTaken>(`/v1/account/offers/${offer.id}/take`, {
        method: "POST",
      });
      if (taken.activated && taken.bonusMinor > 0 && taken.currency) {
        toast.success(
          translate("bonusCredited", {
            amount: formatMoney(taken.bonusMinor, taken.currency, locale),
          }),
        );
      } else {
        toast.success(translate("taken"));
      }
      await mutate();
    } catch (takeError) {
      toast.error((takeError as ApiError).message);
    } finally {
      setBusy(null);
    }
  }

  async function dismiss(id: string) {
    setBusy(id);
    try {
      await apiFetch(`/v1/account/offers/${id}/dismiss`, { method: "POST" });
      toast.success(translate("dismissed"));
      await mutate();
    } catch (dismissError) {
      toast.error((dismissError as ApiError).message);
    } finally {
      setBusy(null);
      setDismissing(null);
    }
  }

  if (isLoading) {
    return <ListSkeleton rows={2} />;
  }
  if (error) {
    return (
      <AccountNotice description={translate("failedDescription")} title={translate("failed")} />
    );
  }
  const offers = data?.items ?? [];
  if (offers.length === 0) {
    return <AccountNotice description={translate("emptyDescription")} title={translate("empty")} />;
  }

  return (
    <div className="animate-step-in space-y-3">
      {offers.length > 1 && (
        <p className="px-1 text-[13px] text-muted-foreground">{translate("several")}</p>
      )}
      <ul className="space-y-3">
        {offers.map((offer) => (
          <li key={offer.id}>
            <OfferCard
              busy={busy !== null}
              offer={offer}
              onDismiss={() => setDismissing(offer.id)}
              onTake={() => take(offer)}
            />
          </li>
        ))}
      </ul>

      <ConfirmDialog
        cancelLabel={translate("keep")}
        confirmLabel={translate("dismiss")}
        description={translate("dismissDescription")}
        destructive
        onConfirm={() => dismissing && dismiss(dismissing)}
        onOpenChange={(open) => !open && setDismissing(null)}
        open={dismissing !== null}
        pending={busy !== null}
        title={translate("dismissTitle")}
      />
    </div>
  );
}

/**
 * One offer: the discount as a figure, the operator's words, when it ends,
 * how it applies, and the one thing to do with it.
 */
function OfferCard({
  busy,
  offer,
  onDismiss,
  onTake,
}: {
  busy: boolean;
  offer: Offer;
  onDismiss: () => void;
  onTake: () => void;
}) {
  const translate = useTranslations("account.offers");
  const format = useFormatter();
  const now = useNow({ updateInterval: 60_000 });
  const money = useMoney({ trimZeroFraction: true });

  const figure =
    offer.kind === "percent" && offer.value
      ? `\u2212${offer.value / 100}%`
      : offer.kind === "fixed" && offer.value && offer.currency
        ? `\u2212${money(offer.value, offer.currency)}`
        : "";
  const taken = Boolean(offer.activatedAt);
  const timed = (offer.activationHours ?? 0) > 0;
  // What taking would still do: start a timed discount, pay a bonus.
  const waiting = timed && !taken;
  const bonus =
    !taken && (offer.bonusMinor ?? 0) > 0 && offer.bonusCurrency
      ? money(offer.bonusMinor ?? 0, offer.bonusCurrency)
      : "";
  const ends = new Date(offer.expiresAt);
  const soon = ends.getTime() - now.getTime() < SOON_MS;
  const date = format.dateTime(ends, { day: "numeric", month: "long" });

  return (
    <article className="space-y-4 rounded-xl border border-border bg-card p-4 pb-2">
      <div className="flex items-start gap-3">
        {figure && (
          <span
            className="grid h-14 min-w-14 shrink-0 place-items-center rounded-xl bg-primary/15 px-2.5 font-bold text-[19px] text-foreground tracking-[-0.03em]"
            data-numeric
          >
            {figure}
          </span>
        )}
        <div className="min-w-0 space-y-1">
          <h2 className="font-semibold text-[16px] leading-snug tracking-[-0.01em]">
            {offer.title}
          </h2>
          {offer.terms && (
            <p className="whitespace-pre-line text-[13px] text-muted-foreground leading-relaxed">
              {offer.terms}
            </p>
          )}
        </div>
      </div>

      <ul className="space-y-2 border-border border-t pt-3 text-[13px] leading-snug">
        <Fact icon={Clock} warn={soon && !waiting}>
          {waiting
            ? translate("takeBy", { date })
            : soon
              ? translate("endsSoon", { when: format.relativeTime(ends, now) })
              : translate("until", { date })}
        </Fact>
        <Fact icon={Check}>
          {waiting ? translate("timed", { hours: offer.activationHours ?? 0 }) : translate("auto")}
        </Fact>
        {bonus && <Fact icon={Gift}>{translate("bonus", { amount: bonus })}</Fact>}
      </ul>

      <div className="space-y-1">
        {waiting || bonus ? (
          <Button className="w-full" disabled={busy} onClick={onTake} size="lg">
            {waiting ? translate("activate") : translate("takeBonus", { amount: bonus })}
          </Button>
        ) : (
          <Button asChild className="w-full" size="lg">
            <Link href="/account/store">{translate("use")}</Link>
          </Button>
        )}
        {/* Giving an offer up is possible and is nobody's reason for coming
            here, so it is a line of text under the button, not a second one. */}
        <button
          className="min-h-11 w-full rounded-md text-[13px] text-subtle-foreground underline-offset-2 hover:underline focus-visible:outline-2 focus-visible:outline-ring disabled:opacity-50"
          disabled={busy}
          onClick={onDismiss}
          type="button"
        >
          {translate("dismiss")}
        </button>
      </div>
    </article>
  );
}

function Fact({
  children,
  icon: Icon,
  warn,
}: {
  children: React.ReactNode;
  icon: React.ComponentType<{ className?: string }>;
  warn?: boolean;
}) {
  return (
    <li className={cn("flex items-start gap-2.5", warn ? "text-warning" : "text-muted-foreground")}>
      <Icon aria-hidden className="mt-px size-4 shrink-0" />
      <span className="min-w-0">{children}</span>
    </li>
  );
}
