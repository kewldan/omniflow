"use client";

import useSWR from "swr";

import type { PlanCatalogue } from "@/components/account/commerce/types";
import type { AccountSubscription } from "@/components/account/subscription-card";
import { type ApiError, fetcher } from "@/lib/api";

/**
 * Where "Renew" leads.
 *
 * Straight to the checkout for the customer's own plan, when the catalogue
 * names exactly one plan they hold, may extend, and that is this subscription's
 * — the checkout opens itself from the link. The store otherwise. The
 * subscription says only its plan's name, so with several subscriptions the
 * name is what ties one to a plan; the server still decides whether that
 * extension is allowed. The catalogue is the same one the store tab reads, so
 * this also has it ready.
 */
export function useRenewHref(subscription: AccountSubscription, several: boolean): string {
  const { data } = useSWR<PlanCatalogue, ApiError>("/v1/account/plans", fetcher, {
    revalidateOnFocus: false,
    shouldRetryOnError: false,
  });
  const held = (data?.items ?? []).filter(
    (plan) =>
      plan.held &&
      plan.eligible &&
      plan.operations.includes("extension") &&
      (!several || plan.name === subscription.plan),
  );
  if (held.length !== 1) {
    return "/account/store";
  }
  const target = several ? `&subscription=${encodeURIComponent(subscription.id)}` : "";
  return `/account/checkout?renew=${encodeURIComponent(held[0].planVersionId)}${target}`;
}
