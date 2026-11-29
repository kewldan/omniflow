"use client";

import { Button } from "@omniflow/ui/button";
import { BadgePercent, ReceiptText, ShoppingBag, Tag, Wallet } from "lucide-react";
import Link from "next/link";
import { useFormatter, useTranslations } from "next-intl";
import useSWR from "swr";

import { HubNav, type HubNavItem } from "@/components/account/account/hub-nav";
import { useLoyaltyText } from "@/components/account/account/loyalty-standing";
import type { LoyaltyStanding } from "@/components/account/account/types";
import { PlanCard } from "@/components/account/commerce/plan-card";
import type { PlanCatalogue } from "@/components/account/commerce/types";
import { useOpenCheckout } from "@/components/account/commerce/use-checkout";
import { AccountNotice, ListSkeleton, SectionLabel } from "@/components/account/state";
import { type ApiError, fetcher } from "@/lib/api";
import { useMoney } from "@/lib/format";
import { shopHref, useShopProducts } from "@/lib/shop-products";

/**
 * The store: what may be bought, and what is already half-bought.
 *
 * The catalogue is the whole screen. Eligibility, the operations offered against
 * each plan, and the price in the settlement currency all arrive decided from
 * `GET /plans`, so this page sorts nothing, filters nothing, and hides nothing —
 * a plan the customer cannot start still appears, with the server's reason under
 * it, because a customer who was told about a plan and cannot find it assumes
 * the panel is broken rather than that they are ineligible. The one thing the
 * server leaves out is a trial the customer can never take again.
 *
 * An unfinished checkout is surfaced at the top rather than left to be
 * rediscovered. There is only ever one, and starting another replaces it, so a
 * customer who wandered off mid-purchase should be offered the way back before
 * they unknowingly throw it away.
 *
 * Above the plans is what the customer brings to the purchase: an offer made
 * to them, the discount their tier gives, the balance in their wallet. Each of
 * those changes what a plan costs them, and none of them was on this screen —
 * a customer met their discount for the first time as a line at the checkout.
 */
export default function StorePage() {
  const translate = useTranslations("account.commerce");
  const { data, error, isLoading } = useSWR<PlanCatalogue, ApiError>("/v1/account/plans", fetcher);
  const { checkout } = useOpenCheckout();
  // Renewing the only subscription a customer holds asks nothing the plan page
  // could answer, so that card's button goes to the checkout.
  const { data: overview } = useSWR<{ subscriptions: unknown[] }, ApiError>(
    "/v1/account/overview",
    fetcher,
    { revalidateOnFocus: false },
  );
  const direct = overview?.subscriptions.length === 1;

  return (
    <div className="space-y-4">
      {checkout && (
        <section className="animate-step-in space-y-3 rounded-lg border border-primary/40 bg-card p-4">
          <div>
            <p className="font-semibold text-[13.5px]">{translate("store.resume.title")}</p>
            <p className="mt-1 text-[12.5px] text-muted-foreground leading-relaxed">
              {translate("store.resume.description", { plan: checkout.plan.name })}
            </p>
          </div>
          <Button asChild className="w-full" size="lg">
            <Link href="/account/checkout">{translate("store.resume.action")}</Link>
          </Button>
        </section>
      )}

      <Benefits />

      <SectionLabel>{translate("store.plans")}</SectionLabel>
      <PlanList direct={direct} error={error} isLoading={isLoading} plans={data?.items} />

      <More />
    </div>
  );
}

/**
 * What the customer brings to a purchase: an offer, a standing discount, a
 * balance. A row each, only for the ones they have; nothing at all for a
 * customer with none of them.
 */
function Benefits() {
  const translate = useTranslations("account");
  const format = useFormatter();
  const money = useMoney({ trimZeroFraction: true });
  const { discount } = useLoyaltyText();
  const quiet = { revalidateOnFocus: false, shouldRetryOnError: false };
  const { data: offers } = useSWR<
    { items?: { id: string; title: string; expiresAt: string }[] },
    ApiError
  >("/v1/account/offers", fetcher, quiet);
  const { data: loyalty } = useSWR<LoyaltyStanding, ApiError>(
    "/v1/account/loyalty",
    fetcher,
    quiet,
  );
  const { data: wallet } = useSWR<
    { balances: { currency: string; availableMinor: number }[]; currency: string },
    ApiError
  >("/v1/account/wallet?limit=20", fetcher, quiet);

  const offer = offers?.items?.[0];
  const tier = loyalty?.enabled && loyalty.evaluated ? loyalty.tier : undefined;
  const balance = wallet?.balances.find((item) => item.currency === wallet.currency);
  const rows: HubNavItem[] = [
    ...(offer
      ? [
          {
            description: translate("bonuses.offerUntil", {
              date: format.dateTime(new Date(offer.expiresAt), { day: "numeric", month: "long" }),
            }),
            href: "/account/offers",
            icon: Tag,
            label: offer.title,
          },
        ]
      : []),
    ...(tier && tier.discountBps > 0
      ? [
          {
            description: translate("bonuses.discount.auto"),
            href: "/account/bonuses",
            icon: BadgePercent,
            label: translate("commerce.store.discount", { percent: discount(tier.discountBps) }),
          },
        ]
      : []),
    ...(balance && balance.availableMinor > 0
      ? [
          {
            href: "/account/wallet",
            icon: Wallet,
            label: translate("nav.wallet"),
            value: money(balance.availableMinor, balance.currency),
          },
        ]
      : []),
  ];
  if (rows.length === 0) {
    return null;
  }
  return <HubNav items={rows} label={translate("commerce.store.benefits")} />;
}

/**
 * What else the store leads to: the digital goods, where the installation
 * sells any, and the customer's orders.
 *
 * The goods are listed only when there are some — an installation selling none
 * used to advertise a shop that answered "digital goods are not sold here".
 * The orders are here because this is where a customer was standing when they
 * made one.
 */
function More() {
  const translate = useTranslations("account.commerce");
  const products = useShopProducts();
  const rows: HubNavItem[] = [
    ...(products && products.length > 0
      ? [
          {
            description: translate("store.shop.description"),
            href: shopHref(products),
            icon: ShoppingBag,
            label: translate("store.shop.title"),
          },
        ]
      : []),
    { href: "/account/orders", icon: ReceiptText, label: translate("store.orders") },
  ];
  return (
    <>
      <SectionLabel>{translate("store.more")}</SectionLabel>
      <HubNav items={rows} label={translate("store.more")} />
    </>
  );
}

/** The catalogue with its own loading, empty, and error states. */
function PlanList({
  direct,
  error,
  isLoading,
  plans,
}: {
  direct: boolean;
  error?: ApiError;
  isLoading: boolean;
  plans?: PlanCatalogue["items"];
}) {
  const translate = useTranslations("account.commerce");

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
  if (!plans || plans.length === 0) {
    return (
      <AccountNotice
        description={translate("store.emptyDescription")}
        title={translate("store.empty")}
      />
    );
  }
  return (
    <section className="space-y-3">
      {plans.map((plan) => (
        <PlanCard direct={direct} key={plan.planVersionId} plan={plan} />
      ))}
    </section>
  );
}
