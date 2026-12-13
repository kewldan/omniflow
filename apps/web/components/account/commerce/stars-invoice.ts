"use client";

import { toast } from "@omniflow/ui/toast";
import { useTranslations } from "next-intl";
import { useCallback, useState } from "react";

import { useMiniApp } from "@/components/account/miniapp";
import { apiFetch } from "@/lib/api";
import { useRevalidateCommerce } from "@/lib/polling";
import { canOpenTelegramInvoice, openTelegramInvoice } from "@/lib/tma";

/**
 * Paying a Telegram Stars order without leaving the panel.
 *
 * Inside Telegram the invoice opens over the page; `available` is false
 * everywhere else, and the caller sends the customer to the bot's chat. The
 * order must already have its Stars payment started.
 *
 * "Paid" from the client settles nothing. The charge reaches the bot and the
 * order changes when it is settled there, so the answer only starts a re-read.
 */
export function useStarsInvoice(onPaid?: () => void) {
  const translate = useTranslations("account.commerce.order.handoff.telegram_invoice");
  const { inMiniApp } = useMiniApp();
  const revalidate = useRevalidateCommerce();
  const [busy, setBusy] = useState(false);

  const open = useCallback(
    async (orderId: string) => {
      setBusy(true);
      try {
        const { url } = await apiFetch<{ url: string }>(
          `/v1/account/orders/${orderId}/stars-invoice`,
          { method: "POST" },
        );
        const status = await openTelegramInvoice(url);
        if (status === "paid" || status === "pending") {
          onPaid?.();
        } else if (status === "failed") {
          toast.error(translate("failed"));
        }
      } catch {
        toast.error(translate("failed"));
      } finally {
        setBusy(false);
        void revalidate();
      }
    },
    [onPaid, revalidate, translate],
  );

  return { available: inMiniApp && canOpenTelegramInvoice(), busy, open };
}
