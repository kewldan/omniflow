"use client";

import useSWR from "swr";

import { SUPPORT_TICKETS_KEY } from "@/components/account/support/types";
import { useAccount } from "@/lib/account-session";
import { type ApiError, fetcher } from "@/lib/api";

/**
 * What the navigation knows beyond its labels.
 *
 * `unread` is how many support replies the customer has not opened. A reply
 * used to be visible only on the support page, so a customer who sat on the
 * dashboard waiting for one saw nothing change. The key is the support list's
 * own first page: the live stream and the conversation screen already refresh
 * it, and on the support page it costs no second request.
 *
 * `renewal` is whether the installation offers automatic renewal for any of
 * the customer's subscriptions. Where it does not, the entry that leads to
 * its settings has nothing behind it and is left out.
 */
export function useNavFacts(): { renewal: boolean; unread: number } {
  const { session } = useAccount();
  const quiet = { revalidateOnFocus: false, shouldRetryOnError: false };
  const { data: tickets } = useSWR<{ items?: { unreadCount: number }[] }, ApiError>(
    session ? SUPPORT_TICKETS_KEY : null,
    fetcher,
    quiet,
  );
  const { data: renewal } = useSWR<
    { available: boolean; subscriptions?: { supported: boolean }[] },
    ApiError
  >(session ? "/v1/account/renewal" : null, fetcher, quiet);

  return {
    renewal: Boolean(renewal?.available && renewal.subscriptions?.some((item) => item.supported)),
    unread: (tickets?.items ?? []).reduce((sum, ticket) => sum + ticket.unreadCount, 0),
  };
}

/** A count beside a navigation entry; nothing when there is nothing to count. */
export function NavBadge({ count }: { count: number }) {
  if (count <= 0) {
    return null;
  }
  return (
    <span className="ml-auto flex h-5 min-w-5 shrink-0 items-center justify-center rounded-full bg-primary px-1 font-semibold text-[11px] text-primary-foreground tabular-nums">
      {count > 9 ? "9+" : count}
    </span>
  );
}
