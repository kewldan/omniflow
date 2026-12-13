"use client";

import { Badge } from "@omniflow/ui/badge";
import { Button } from "@omniflow/ui/button";
import { cn } from "@omniflow/ui/lib/utils";
import { Check, ChevronRight, Copy, Gift, Share2, Tag } from "lucide-react";
import Link from "next/link";
import { useSearchParams } from "next/navigation";
import { useFormatter, useTranslations } from "next-intl";
import useSWR from "swr";

import { DailyGames } from "@/components/account/account/daily-games";
import { Engagement } from "@/components/account/account/engagement";
import { HubNav } from "@/components/account/account/hub-nav";
import { useLoyaltyText } from "@/components/account/account/loyalty-standing";
import {
  inviteeReward,
  inviterReward,
  isRewarded,
  useRewardLabel,
} from "@/components/account/account/payout-terms";
import { useReferralInsights } from "@/components/account/account/referral-insights";
import { useShare } from "@/components/account/account/share-link";
import type {
  LoyaltyStanding as Loyalty,
  ReferralSummary,
} from "@/components/account/account/types";
import { RedeemCode } from "@/components/account/commerce/redeem-code";
import { SectionLabel } from "@/components/account/state";
import { type ApiError, fetcher } from "@/lib/api";
import { useMoney } from "@/lib/format";
import { useRevalidateCommerce } from "@/lib/polling";

type Offer = { id: string; title: string; expiresAt: string };

/**
 * What the customer can get, on one screen.
 *
 * The discount they already have, the offers made to them, what inviting a
 * friend gives both of them, gifts, and a code somebody handed them. Each of
 * these had a screen of its own, reached from a different place — and two of
 * them from no place at all on a phone — so a customer met a discount for the
 * first time as a line at checkout. This says what is theirs before they pay,
 * in the order of how soon it is worth something: what applies already, what
 * is waiting, what they can earn.
 *
 * Every block reads its own route and is left out when its programme is off,
 * so an installation running one of them gets a short page, not a page of
 * apologies. The details stay where they were; this links to them.
 */
export default function BonusesPage() {
  const translate = useTranslations("account");
  const revalidateCommerce = useRevalidateCommerce();
  const quiet = { revalidateOnFocus: false, shouldRetryOnError: false };
  const { data: offers, mutate: refreshOffers } = useSWR<{ items?: Offer[] }, ApiError>(
    "/v1/account/offers",
    fetcher,
    quiet,
  );
  const format = useFormatter();

  // Somebody who followed a link with a code in it came to enter that code,
  // so the field is the first thing on the screen and not the fifth.
  const arrived = useSearchParams().has("code");
  const redeem = (
    <RedeemCode
      onRedeemed={() => {
        void refreshOffers();
        void revalidateCommerce();
      }}
    />
  );

  return (
    <div className="animate-step-in space-y-5">
      {arrived && redeem}
      <Discount />

      {(offers?.items ?? []).length > 0 && (
        <>
          <SectionLabel>{translate("bonuses.offers")}</SectionLabel>
          <HubNav
            items={(offers?.items ?? []).map((offer) => ({
              description: translate("bonuses.offerUntil", {
                date: format.dateTime(new Date(offer.expiresAt), { day: "numeric", month: "long" }),
              }),
              href: "/account/offers",
              icon: Tag,
              // The list page is one address for every offer, so the row is
              // keyed by the offer and not by where it leads.
              key: offer.id,
              label: offer.title,
            }))}
            label={translate("bonuses.offers")}
          />
        </>
      )}

      <Invite />

      <SectionLabel>{translate("bonuses.more")}</SectionLabel>
      <HubNav
        items={[
          {
            description: translate("bonuses.giftsHint"),
            href: "/account/gifts",
            icon: Gift,
            label: translate("nav.gifts"),
          },
        ]}
        label={translate("bonuses.more")}
      />
      {!arrived && redeem}

      <Engagement />
      <DailyGames />
    </div>
  );
}

/**
 * The discount the customer already has, and how far the next one is.
 *
 * The loyalty ladder is a table of tiers and thresholds; what a customer wants
 * from it is one number — what comes off the price — and whether a little more
 * would raise it. The table is a link away.
 */
function Discount() {
  const translate = useTranslations("account");
  const { discount, metricValue, tierName } = useLoyaltyText();
  // "800 ₽" here, not "800,00 ₽": a distance to walk, not a sum to pay.
  const money = useMoney({ trimZeroFraction: true });
  const { data } = useSWR<Loyalty, ApiError>("/v1/account/loyalty", fetcher, {
    revalidateOnFocus: false,
    shouldRetryOnError: false,
  });
  // Off, or on with nobody placed yet: there is no number to state, and the
  // ladder page says "pending" in full for whoever goes looking.
  if (!data?.enabled || !data.evaluated || !data.tier) {
    return null;
  }
  const { next, rules, tier } = data;
  // Most customers start on a tier with no discount. A large "0%" would be the
  // first thing they read here, so the card leads with the discount that is
  // coming and says how far it is — muted, because it is not theirs yet.
  const earned = tier.discountBps > 0;
  if (!earned && !next) {
    return null;
  }
  const percent = Math.min(100, Math.max(0, data.percent ?? 0));
  const remaining =
    rules.metric === "spend"
      ? money(data.remaining ?? 0, rules.currency)
      : metricValue(data.remaining ?? 0, rules.metric, rules.currency);
  const ahead = next
    ? translate(earned ? "bonuses.discount.next" : "bonuses.discount.first", {
        percent: discount(next.discountBps),
        remaining,
      })
    : translate("bonuses.discount.top");

  return (
    <section className="space-y-4 rounded-xl border border-border bg-card p-4">
      <div className="flex items-start justify-between gap-3">
        <div className="min-w-0 space-y-2">
          <p className="text-[12.5px] text-subtle-foreground">
            {translate(earned ? "bonuses.discount.label" : "bonuses.discount.upcoming")}
          </p>
          <p
            className={cn(
              "font-bold text-[48px] leading-none tracking-[-0.045em]",
              !earned && "text-muted-foreground",
            )}
            data-numeric
          >
            {discount(earned ? tier.discountBps : (next?.discountBps ?? 0))}
          </p>
        </div>
        <Badge variant={earned ? "success" : "outline"}>{tierName(tier)}</Badge>
      </div>

      <div className="space-y-2">
        <p className="text-[13.5px] leading-snug">{ahead}</p>
        {next && (
          <div aria-label={ahead} className="h-1 overflow-hidden rounded-full bg-muted" role="img">
            <div className="h-full rounded-full bg-primary" style={{ width: `${percent}%` }} />
          </div>
        )}
      </div>

      <div className="flex items-center justify-between gap-3 border-border border-t pt-3">
        <p className="min-w-0 text-[12.5px] text-muted-foreground leading-snug">
          {translate(earned ? "bonuses.discount.auto" : "bonuses.discount.none")}
        </p>
        <Link
          className="flex shrink-0 items-center gap-0.5 font-medium text-[13px] text-accent-foreground hover:underline"
          href="/account/bonuses/loyalty"
        >
          {translate("bonuses.discount.details")}
          <ChevronRight aria-hidden className="size-4" />
        </Link>
      </div>
    </section>
  );
}

/**
 * Inviting a friend: what each side gets, and the link on one button.
 *
 * The reward is stated as two figures — yours and the friend's — because that
 * is the whole pitch and the sentence that carried it took three lines. The
 * code, the QR, the payout rules and the history are on the invite screen.
 */
function Invite() {
  const translate = useTranslations("account");
  const invites = useTranslations("account.account");
  const { data } = useSWR<ReferralSummary, ApiError>("/v1/account/referrals", fetcher, {
    revalidateOnFocus: false,
    shouldRetryOnError: false,
  });
  const { data: insights } = useReferralInsights();
  const label = useRewardLabel(data?.program.currency ?? "");
  const friend = data ? inviteeReward(data.program) : { days: 0, minor: 0 };
  const mine = data ? inviterReward(data.program, insights?.rewardChoice) : { days: 0, minor: 0 };
  const { copy, share, shared } = useShare({
    code: data?.code ?? "",
    link: data?.link ?? "",
    shareText: isRewarded(friend)
      ? invites("referrals.shareText", { reward: label(friend) })
      : invites("referrals.shareTextPlain"),
    shareTitle: invites("referrals.shareTitle"),
  });

  if (!data?.program.enabled) {
    return null;
  }

  return (
    <section className="space-y-4 rounded-xl border border-border bg-card p-4">
      <h2 className="font-semibold text-[17px] leading-snug tracking-[-0.01em]">
        {translate("bonuses.invite.title")}
      </h2>
      {(isRewarded(mine) || isRewarded(friend)) && (
        <dl className="grid grid-cols-2 gap-2">
          {isRewarded(mine) && (
            <Side label={invites("referrals.inviterReward")}>{label(mine)}</Side>
          )}
          {isRewarded(friend) && (
            <Side label={invites("referrals.inviteeReward")}>{label(friend)}</Side>
          )}
        </dl>
      )}
      {/* Without a public address there is no link to send; the invite screen
          shows the code and says why. */}
      {data.linkAvailable && data.link && (
        <div className="flex gap-2">
          <Button className="flex-1" onClick={share} size="lg">
            {shared === "sent" ? <Check aria-hidden /> : <Share2 aria-hidden />}
            {invites("referrals.share")}
          </Button>
          <Button aria-label={invites("referrals.copy")} onClick={copy} size="lg" variant="outline">
            {shared === "copied" ? <Check aria-hidden /> : <Copy aria-hidden />}
          </Button>
        </div>
      )}
      <Link
        className="flex min-h-11 items-center gap-2.5 rounded-lg bg-well px-3.5 py-2.5 transition-colors hover:bg-muted"
        href="/account/referrals"
      >
        <span className="min-w-0 flex-1 text-[13.5px]">
          {translate("bonuses.invite.stats", {
            invited: data.invited,
            qualified: data.qualified,
          })}
        </span>
        <span className="sr-only">{translate("bonuses.invite.details")}</span>
        <ChevronRight aria-hidden className="size-4 shrink-0 text-subtle-foreground" />
      </Link>
    </section>
  );
}

function Side({ children, label }: { children: string; label: string }) {
  return (
    <div className="min-w-0 space-y-2 rounded-lg bg-well px-3.5 py-3">
      <dt className="text-[12.5px] text-subtle-foreground">{label}</dt>
      <dd className="font-semibold text-[15px] leading-snug">{children}</dd>
    </div>
  );
}
