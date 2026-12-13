"use client";

import { Badge } from "@omniflow/ui/badge";
import { Button } from "@omniflow/ui/button";
import { Input } from "@omniflow/ui/input";
import { Label } from "@omniflow/ui/label";
import { cn } from "@omniflow/ui/lib/utils";
import { toast } from "@omniflow/ui/toast";
import {
  Check,
  ChevronRight,
  Clock,
  Copy,
  Gift as GiftIcon,
  Share2,
  Ticket,
  X,
} from "lucide-react";
import Link from "next/link";
import { useTranslations } from "next-intl";
import { type ComponentType, useId, useState } from "react";
import useSWR from "swr";

import { HubNav } from "@/components/account/account/hub-nav";
import { ownPeriodDays } from "@/components/account/commerce/periods";
import type { PlanCatalogue } from "@/components/account/commerce/types";
import { useMiniApp } from "@/components/account/miniapp";
import { AccountNotice, ListSkeleton, SectionLabel } from "@/components/account/state";
import { Timestamp } from "@/components/intl/timestamp";
import { ApiError, apiFetch, fetcher } from "@/lib/api";
import { useMoney } from "@/lib/format";
import { appLinkWith } from "@/lib/start-param";
import { shareThroughTelegram } from "@/lib/tma";

type Gift = {
  id: string;
  orderId: string;
  code?: string;
  codeHint: string;
  kind: string;
  status: string;
  currency: string;
  orderState?: string;
  externalMinor: number;
  expiresAt: string;
  claimedAt?: string;
  createdAt: string;
  /** "@username" or "email" for an addressed gift. */
  recipient?: string;
  /** How far an addressed gift got: waiting, delivered, or closed. */
  delivery?: "waiting" | "delivered" | "closed";
  /** The plan a subscription gift gives. */
  plan?: string;
  /** The sender's wish. */
  message?: string;
};

/** Problem codes a recipient is refused with, each with its own message. */
const RECIPIENT_PROBLEMS = [
  "gift_recipient_invalid",
  "gift_recipient_self",
  "gift_email_unavailable",
] as const;

/**
 * Gifts on the web, as in the bot: buy a subscription for somebody, see the
 * code once, and track what was sent and received. A code someone gave you is
 * redeemed on the rewards screen.
 *
 * A gift in the lists is named by what it gives and whom it is for; the tail
 * of its code is the second line, for telling two alike apart. One that was
 * never paid for leads to its order — it is in no other list, so this row is
 * the only way back to it.
 */
export default function GiftsPage() {
  const translate = useTranslations("account");
  const { data, error, isLoading, mutate } = useSWR<{ sent: Gift[]; received: Gift[] }, ApiError>(
    "/v1/account/gifts",
    fetcher,
  );
  const sent = data?.sent ?? [];
  const received = data?.received ?? [];

  return (
    <div className="space-y-5">
      <BuyGift onBought={() => void mutate()} />

      {isLoading ? (
        <ListSkeleton rows={2} />
      ) : error ? (
        <AccountNotice title={translate("gifts.error")} variant="danger" />
      ) : (
        <>
          {sent.length > 0 && <GiftList gifts={sent} title={translate("gifts.sent")} />}
          {received.length > 0 && (
            <GiftList gifts={received} received title={translate("gifts.received")} />
          )}
        </>
      )}

      <HubNav
        items={[
          {
            description: translate("gifts.haveCodeHint", { section: translate("nav.bonuses") }),
            href: "/account/bonuses",
            icon: Ticket,
            label: translate("gifts.haveCode"),
          },
        ]}
        label={translate("gifts.haveCode")}
      />
    </div>
  );
}

function GiftList({
  gifts,
  received = false,
  title,
}: {
  gifts: Gift[];
  received?: boolean;
  title: string;
}) {
  return (
    <section className="space-y-3">
      <SectionLabel>{title}</SectionLabel>
      <ul className="divide-y divide-border overflow-hidden rounded-xl border border-border bg-card">
        {gifts.map((gift) => (
          <li key={gift.id}>
            <GiftRow gift={gift} received={received} />
          </li>
        ))}
      </ul>
    </section>
  );
}

/** How a gift's status is drawn at the head of its row. */
const MARKS: Record<string, [ComponentType<{ className?: string }>, string]> = {
  claimed: [Check, "bg-success/12 text-success"],
  deliverable: [GiftIcon, "bg-primary/12 text-foreground"],
  pending: [Clock, "bg-warning/15 text-warning"],
};

function GiftRow({ gift, received }: { gift: Gift; received: boolean }) {
  const translate = useTranslations("account.gifts");
  const money = useMoney({ trimZeroFraction: true });
  const [Mark, tint] = MARKS[gift.status] ?? [X, "bg-muted text-muted-foreground"];
  // The sender's own unpaid gift: nothing has been given yet, and the order
  // behind it is where it gets paid.
  const due = !received && gift.status === "pending" && gift.externalMinor > 0;
  const recipient =
    gift.recipient &&
    translate("recipientFor", {
      recipient: gift.recipient === "email" ? translate("recipientEmail") : gift.recipient,
    });

  const body = (
    <>
      <span
        aria-hidden
        className={cn("grid size-9 shrink-0 place-items-center rounded-full", tint)}
      >
        <Mark className="size-4" />
      </span>
      <span className="min-w-0 flex-1">
        <span className="block font-medium text-[14px] leading-snug">
          {gift.plan || translate("giftFallback")}
          {recipient ? ` · ${recipient}` : ""}
        </span>
        <span className="mt-0.5 block text-[12px] text-subtle-foreground leading-snug">
          <span className="font-mono">…{gift.codeHint}</span>
          {" · "}
          <Timestamp value={gift.claimedAt ?? gift.createdAt} />
          {gift.delivery && !due ? ` · ${translate(`delivery.${gift.delivery}`)}` : ""}
        </span>
        {gift.message && (
          <span className="mt-1 block text-[12.5px] text-muted-foreground leading-snug">
            «{gift.message}»
          </span>
        )}
      </span>
      {due ? (
        <span className="shrink-0 font-semibold text-[13px] text-warning">
          {translate("pay", { amount: money(gift.externalMinor, gift.currency) })}
        </span>
      ) : (
        gift.status !== "claimed" && (
          <Badge variant="outline">{translate(`status.${gift.status}`)}</Badge>
        )
      )}
      {due && <ChevronRight aria-hidden className="size-4 shrink-0 text-subtle-foreground" />}
    </>
  );
  const row = "flex min-h-[64px] items-center gap-3 px-4 py-3";

  return due ? (
    <Link
      className={cn(
        row,
        "transition-colors hover:bg-accent focus-visible:bg-accent focus-visible:outline-2 focus-visible:outline-ring focus-visible:-outline-offset-2",
      )}
      href={`/account/orders/${gift.orderId}`}
    >
      {body}
    </Link>
  ) : (
    <div className={row}>{body}</div>
  );
}

function BuyGift({ onBought }: { onBought: () => void }) {
  const translate = useTranslations("account");
  const money = useMoney({ trimZeroFraction: true });
  const messageId = useId();
  const recipientId = useId();
  const { data } = useSWR<PlanCatalogue, ApiError>("/v1/account/plans", fetcher);
  const plans = (data?.items ?? []).filter((plan) => plan.kind !== "trial");
  const [picked, setPicked] = useState("");
  const [message, setMessage] = useState("");
  const [recipient, setRecipient] = useState("");
  const [pending, setPending] = useState(false);
  const [bought, setBought] = useState<Gift | null>(null);
  // With nothing picked the first plan is the choice: two plans do not need a
  // step that asks which before the price can be shown.
  const plan = plans.find((item) => item.planVersionId === picked) ?? plans[0];

  async function buy() {
    if (!plan) {
      return;
    }
    setPending(true);
    try {
      const gift = await apiFetch<Gift>("/v1/account/gifts", {
        body: JSON.stringify({
          planVersionId: plan.planVersionId,
          currency: plan.price.currency,
          message: message.trim(),
          recipient: recipient.trim(),
        }),
        headers: { "Idempotency-Key": crypto.randomUUID() },
        method: "POST",
      });
      setBought(gift);
      setMessage("");
      setRecipient("");
      onBought();
    } catch (failure) {
      const code = failure instanceof ApiError ? failure.code : "";
      const known = RECIPIENT_PROBLEMS.find((problem) => problem === code);
      toast.error(known ? translate(`gifts.recipientProblem.${known}`) : translate("gifts.failed"));
    } finally {
      setPending(false);
    }
  }

  if (bought) {
    return <BoughtGift gift={bought} onAnother={() => setBought(null)} />;
  }

  return (
    // Fields sit further from each other than a label from its own field, so
    // each label reads as the heading of the control under it rather than as a
    // footnote to the one above.
    <section className="space-y-4 rounded-xl border border-border bg-card p-4">
      <div className="space-y-1.5">
        <h2 className="font-semibold text-[17px] leading-snug tracking-[-0.01em]">
          {translate("gifts.buyTitle")}
        </h2>
        <p className="text-[13px] text-muted-foreground leading-relaxed">
          {translate("gifts.buyDescription")}
        </p>
      </div>
      {/* The plans are few and each is a price; a closed list hid both the
          choice and what it costs behind a press. */}
      <fieldset className="space-y-2">
        <legend className="pb-2 font-medium text-[13px]">{translate("gifts.plan")}</legend>
        {plans.map((item) => (
          <label
            className="flex min-h-[56px] cursor-pointer items-center gap-3 rounded-xl border border-border px-4 py-2.5 transition-colors hover:border-foreground/25 has-[:checked]:border-primary has-[:checked]:bg-accent/40 has-[:focus-visible]:outline-2 has-[:focus-visible]:outline-ring has-[:focus-visible]:outline-offset-2"
            key={item.planVersionId}
          >
            <input
              checked={item.planVersionId === plan?.planVersionId}
              className="sr-only"
              name="gift-plan"
              onChange={() => setPicked(item.planVersionId)}
              type="radio"
            />
            <span className="min-w-0 flex-1">
              <span className="block font-semibold text-[15px]">{item.name}</span>
              <span className="block text-[12.5px] text-muted-foreground">
                {translate("commerce.period.days", { count: ownPeriodDays(item.durationSeconds) })}
              </span>
            </span>
            <span className="shrink-0 font-semibold text-[15px]" data-numeric>
              {money(item.price.amountMinor, item.price.currency)}
            </span>
          </label>
        ))}
      </fieldset>
      <div className="flex flex-col gap-1.5">
        <Label htmlFor={recipientId}>{translate("gifts.recipient")}</Label>
        <Input
          aria-describedby={`${recipientId}-hint`}
          autoComplete="off"
          id={recipientId}
          maxLength={254}
          onChange={(event) => setRecipient(event.target.value)}
          placeholder={translate("gifts.recipientPlaceholder")}
          value={recipient}
        />
        <p className="text-[12px] text-muted-foreground leading-relaxed" id={`${recipientId}-hint`}>
          {translate("gifts.recipientHint")}
        </p>
      </div>
      <div className="flex flex-col gap-1.5">
        <Label htmlFor={messageId}>{translate("gifts.message")}</Label>
        <Input
          id={messageId}
          maxLength={500}
          onChange={(event) => setMessage(event.target.value)}
          value={message}
        />
      </div>
      <Button className="w-full" disabled={!plan || pending} onClick={buy} size="lg">
        {pending
          ? translate("gifts.buying")
          : plan
            ? translate("gifts.buyPrice", {
                amount: money(plan.price.amountMinor, plan.price.currency),
              })
            : translate("gifts.buy")}
      </Button>
    </section>
  );
}

/**
 * The gift just bought: its code, shown this once, and what to do with it.
 *
 * The code can be copied, or sent as a link that opens the rewards screen with
 * the code already entered, so the person receiving it has one button to press.
 */
function BoughtGift({ gift, onAnother }: { gift: Gift; onAnother: () => void }) {
  const translate = useTranslations("account.gifts");
  const money = useMoney({ trimZeroFraction: true });
  const { appLink } = useMiniApp();
  const [copied, setCopied] = useState(false);
  const code = gift.code ?? "";
  const due = gift.externalMinor > 0;

  async function copy() {
    try {
      await navigator.clipboard.writeText(code);
      setCopied(true);
      toast.success(translate("codeCopied"));
      setTimeout(() => setCopied(false), 1800);
    } catch {
      toast.error(translate("copyFailed"));
    }
  }

  async function share() {
    const link = `${window.location.origin}/account/bonuses?code=${encodeURIComponent(code)}`;
    const text = translate("shareText", { plan: gift.plan || translate("giftFallback") });
    if (shareThroughTelegram(appLinkWith(appLink, "coupon", code) ?? link, text)) {
      return;
    }
    if (typeof navigator.share === "function") {
      try {
        await navigator.share({ text, url: link });
        return;
      } catch (failure) {
        if ((failure as DOMException)?.name === "AbortError") {
          return;
        }
      }
    }
    try {
      await navigator.clipboard.writeText(`${text} ${link}`);
      toast.success(translate("linkCopied"));
    } catch {
      toast.error(translate("copyFailed"));
    }
  }

  return (
    <section className="space-y-4 rounded-xl border border-border bg-card p-4" role="status">
      <div className="space-y-1.5">
        <h2 className="font-semibold text-[17px] leading-snug tracking-[-0.01em]">
          {translate("codeTitle")}
          {gift.plan ? ` · ${gift.plan}` : ""}
        </h2>
        <p className="text-[13px] text-muted-foreground leading-relaxed">
          {due ? translate("codeAfterPayment") : translate("paidFromWallet")}
        </p>
      </div>
      <div className="flex items-center gap-2 rounded-xl border border-border border-dashed bg-muted/40 py-2 pr-2 pl-4">
        <p className="min-w-0 flex-1 select-all break-all font-mono text-[17px] tracking-wider">
          {code}
        </p>
        <Button aria-label={translate("copyCode")} onClick={copy} size="icon" variant="outline">
          {copied ? <Check aria-hidden /> : <Copy aria-hidden />}
        </Button>
      </div>
      <p className="text-[12.5px] text-muted-foreground leading-relaxed">
        {gift.recipient
          ? translate("recipientDelivery", {
              recipient: gift.recipient === "email" ? translate("recipientEmail") : gift.recipient,
            })
          : translate("codeHint")}
      </p>
      <div className="space-y-2">
        {due && (
          <Button asChild className="w-full" size="lg">
            <Link href={`/account/orders/${gift.orderId}`}>
              {translate("pay", { amount: money(gift.externalMinor, gift.currency) })}
            </Link>
          </Button>
        )}
        <Button className="w-full" onClick={share} size="lg" variant={due ? "outline" : "default"}>
          <Share2 aria-hidden />
          {translate("share")}
        </Button>
        <Button className="w-full" onClick={onAnother} size="lg" variant="ghost">
          {translate("another")}
        </Button>
      </div>
    </section>
  );
}
