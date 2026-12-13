"use client";

import { Button } from "@omniflow/ui/button";
import { Checkbox } from "@omniflow/ui/checkbox";
import { ConfirmDialog } from "@omniflow/ui/confirm-dialog";
import { toast } from "@omniflow/ui/toast";
import { RefreshCw } from "lucide-react";
import Link from "next/link";
import { useParams, useSearchParams } from "next/navigation";
import { useTranslations } from "next-intl";
import { useEffect, useRef, useState } from "react";
import useSWR from "swr";
import {
  FulfillmentNote,
  knownPhase,
  OrderAmounts,
  OrderPhaseBadge,
  OrderProgress,
  PaymentHandoff,
  RefundList,
} from "@/components/account/commerce/order-status";
import { useOrderTitle } from "@/components/account/commerce/order-title";
import {
  choiceKey,
  splitChoiceKey,
  useChoiceCopy,
} from "@/components/account/commerce/payment-choice";
import { PaymentMethodOption } from "@/components/account/commerce/payment-method-option";
import { useProblemMessage } from "@/components/account/commerce/reasons";
import { useStarsInvoice } from "@/components/account/commerce/stars-invoice";
import { TaxReceiptLink } from "@/components/account/commerce/tax-receipt-link";
import type {
  OrderSummary,
  PaymentChoice,
  PaymentHandle,
} from "@/components/account/commerce/types";
import {
  AccountNotice,
  ListSkeleton,
  SectionLabel,
  SlowWaitNotice,
} from "@/components/account/state";
import { Timestamp } from "@/components/intl/timestamp";
import { type ApiError, apiFetch, fetcher } from "@/lib/api";
import { useMoney } from "@/lib/format";
import { useSubmission } from "@/lib/idempotency";
import { useBoundedPolling, useRevalidateCommerce } from "@/lib/polling";

/** Phases that are still moving, and so are worth re-reading on a timer. */
const LIVE_PHASES = ["pending", "awaiting_action", "succeeded", "provisioning"];

/** Order states the API will still cancel; anything later has money against it. */
const CANCELLABLE = ["draft", "pending"];

/** Phases in which a payment is still to be finished somewhere. */
const PAYING = ["awaiting_action", "pending"];

/** Phases that ended without a purchase, where a payment may still be in flight. */
const UNSETTLED = ["failed", "cancelled", "expired"];

/**
 * Starts the payment once, on arrival from the checkout.
 *
 * Mounted only while the order has no payment yet, so a reload or a return
 * from the provider's page — when the intent already exists — does not start
 * another; the ref covers the re-renders in between.
 */
function AutoStart({ onStart }: { onStart: () => void }) {
  const started = useRef(false);
  // biome-ignore lint/correctness/useExhaustiveDependencies: once per arrival; the callback is a new function every render.
  useEffect(() => {
    if (!started.current) {
      started.current = true;
      onStart();
    }
  }, []);
  return null;
}

/**
 * One order, from payment to provisioning.
 *
 * This screen exists because the interesting part of a purchase happens after
 * the customer stops looking at it: a provider redirects them away, a webhook
 * arrives late or never, a worker retries provisioning three times. Every one of
 * those states is read from the server on each render — the phase, the payment,
 * the fulfillment progress — so closing the tab and coming back, or opening the
 * same order in Telegram, shows the same thing. Nothing about where a purchase
 * has got to is remembered in React, which is why reloading mid-provisioning
 * shows provisioning rather than a fresh page pretending nothing has started.
 *
 * The provider's own notification is not trusted to be timely. `POST /refresh`
 * reconciles the payment intent with the provider and returns what the order
 * looks like afterwards, which is a different thing from re-fetching: a
 * re-fetch would faithfully report the same stale row.
 */
export default function OrderPage() {
  const translate = useTranslations("account.commerce");
  const params = useParams<{ orderId: string }>();
  const search = useSearchParams();
  const describeProblem = useProblemMessage();
  const payment = useSubmission();
  const title = useOrderTitle();

  const key = `/v1/account/orders/${params.orderId}`;
  const revalidateCommerce = useRevalidateCommerce();
  const [live, setLive] = useState(false);
  // A moving order is polled; a settled one is not, and a moving one that
  // stays moving is polled ever less often and then not at all — see
  // lib/polling.ts. The customer is told when the wait has become unusual.
  const polling = useBoundedPolling(live);
  const stars = useStarsInvoice(polling.restart);
  const { data, error, isLoading, isValidating, mutate } = useSWR<OrderSummary, ApiError>(
    key,
    fetcher,
    { refreshInterval: polling.delay },
  );
  const phaseIsLive = Boolean(data && LIVE_PHASES.includes(data.phase));
  useEffect(() => {
    setLive(phaseIsLive);
  }, [phaseIsLive]);

  const [busy, setBusy] = useState(false);
  const [cancelling, setCancelling] = useState(false);
  // The method the customer picked on this page. It starts from whatever the
  // server knows — the intent's own provider, then the one the checkout
  // recorded — and, only for the redirect straight from the checkout, the URL.
  const [chosenProvider, setChosenProvider] = useState<string>("");
  const [saveMethod, setSaveMethod] = useState(false);

  const choices = data?.paymentChoices ?? [];
  const serverProvider = data?.payment
    ? data.payment.method
      ? `${data.payment.provider}.${data.payment.method}`
      : data.payment.provider
    : data?.preferredProvider || "";
  const urlProvider = search.get("provider") ?? "";
  const autoPay = search.get("pay") === "1";
  useEffect(() => {
    if (chosenProvider) {
      return;
    }
    const candidate = serverProvider || urlProvider;
    if (candidate && (choices.length === 0 || choices.some((c) => choiceKey(c) === candidate))) {
      setChosenProvider(candidate);
    } else if (choices.length === 1) {
      setChosenProvider(choiceKey(choices[0]));
    }
  }, [choices, chosenProvider, serverProvider, urlProvider]);

  if (isLoading) {
    return <ListSkeleton rows={3} />;
  }
  if (error || !data) {
    return (
      <AccountNotice
        action={
          <Button asChild>
            <Link href="/account/orders">{translate("order.backToOrders")}</Link>
          </Button>
        }
        description={translate("order.notFoundDescription")}
        title={translate("order.notFound")}
        variant="danger"
      />
    );
  }

  const phase = knownPhase(data.phase);
  // Once an intent exists the order's own record wins, because it is what the
  // provider will actually settle against. Before that, the method is whatever
  // the customer chose from the server's list of what can settle this order.
  const provider = serverProvider && data.payment ? serverProvider : chosenProvider;
  const chosenChoice = choices.find((choice) => choiceKey(choice) === provider);
  const saveable = !data.payment && Boolean(chosenChoice?.canSaveMethod);
  const owes = data.externalMinor > 0;
  // Nothing was charged at all: a trial, or a code that took the whole price.
  const free = data.subtotalMinor - data.discountMinor === 0;
  const payable = owes && CANCELLABLE.includes(data.state);
  // The handoff's own button already pays here, so "try again" would only repeat it.
  const paysInPlace =
    stars.available &&
    owes &&
    PAYING.includes(phase) &&
    data.payment?.handoff === "telegram_invoice";
  const moving = LIVE_PHASES.includes(data.phase);
  const done = phase === "completed";
  // The provider is worth asking while the order moves, and after one that
  // ended unpaid — the case where money left a card and the order never heard.
  const checkable = !free && (moving || (UNSETTLED.includes(phase) && Boolean(data.payment)));

  async function startPayment() {
    setBusy(true);
    const idempotencyKey = payment.begin();
    try {
      const handle = await apiFetch<PaymentHandle>(`${key}/payment`, {
        body: JSON.stringify({ ...splitChoiceKey(provider), saveMethod: saveable && saveMethod }),
        headers: { "Idempotency-Key": idempotencyKey },
        method: "POST",
      });
      payment.settle();
      // The operator asked for this button to open the provider's page at
      // once rather than showing the order screen with a link first.
      if (chosenChoice?.openDirectly && handle.handoff === "hosted" && handle.checkoutUrl) {
        window.location.assign(handle.checkoutUrl);
        return;
      }
      // The handoff is rendered from the order rather than from this response, so
      // the same panel appears on a reload. Re-reading is how it gets there.
      const fresh = await mutate();
      polling.restart();
      void revalidateCommerce();
      // Inside Telegram the customer who pressed "pay" gets the invoice itself
      // rather than a second button to it. The button stays for another try.
      if (handle.handoff === "telegram_invoice" && stars.available) {
        void stars.open(params.orderId);
      }
      // "Nothing left to pay" is true only when the order owes nothing. A
      // provider that produced no handoff for an order that still owes money
      // is a different situation, and the re-read order says which.
      if (handle.handoff === "none" && (fresh?.externalMinor ?? data?.externalMinor ?? 0) === 0) {
        toast.success(translate("order.payment.nothingDue"));
      }
    } catch (failure) {
      payment.settle(failure);
      toast.error(describeProblem(failure));
      await mutate();
    } finally {
      setBusy(false);
    }
  }

  async function refresh() {
    setBusy(true);
    try {
      await mutate(await apiFetch<OrderSummary>(`${key}/refresh`, { method: "POST" }), {
        revalidate: false,
      });
      // A manual check is also a fresh start for the automatic one.
      polling.restart();
      void revalidateCommerce();
    } catch (failure) {
      toast.error(describeProblem(failure));
    } finally {
      setBusy(false);
    }
  }

  async function cancel() {
    setBusy(true);
    try {
      await apiFetch(`${key}/cancel`, { method: "POST" });
      await mutate();
      // A cancellation releases a wallet reservation and changes the order
      // list, not only this page.
      void revalidateCommerce();
      toast.success(translate("order.cancelled"));
    } catch (failure) {
      toast.error(describeProblem(failure));
      await mutate();
    } finally {
      setBusy(false);
      setCancelling(false);
    }
  }

  return (
    <div aria-busy={isValidating || busy} className="animate-step-in space-y-5">
      <header className="space-y-3 rounded-xl border border-border bg-card p-4">
        <div className="flex items-start justify-between gap-3">
          <div className="min-w-0">
            <h1 className="font-semibold text-[19px] leading-snug tracking-[-0.02em]">
              {title(data)}
            </h1>
            <p className="mt-1 text-[12.5px] text-subtle-foreground">
              {data.plan}
              {" · "}
              <Timestamp mode="datetime" value={data.createdAt} />
            </p>
          </div>
          <OrderPhaseBadge phase={data.phase} />
        </div>
        <p className="text-[13px] text-muted-foreground leading-relaxed">
          {data.imported
            ? translate("order.importedDescription")
            : translate(`order.phase.${phase}.description`)}
        </p>
        {/* The stages are for an order on its way. One that arrived, or never
            set out, has the sentence above and nothing left to count. */}
        {(moving || phase === "failed") && <OrderProgress order={data} />}
        {done && data.subscriptionId && (
          <Button asChild className="w-full" size="lg">
            <Link href={`/account/subscriptions/${data.subscriptionId}`}>
              {translate("order.viewSubscription")}
            </Link>
          </Button>
        )}
        {(phase === "cancelled" || phase === "expired") && (
          <Button asChild className="w-full" size="lg">
            <Link href="/account/store">{translate("order.again")}</Link>
          </Button>
        )}
      </header>

      {polling.slow && (
        <SlowWaitNotice onCheckAgain={refresh} reference={data.id} stopped={polling.stopped} />
      )}

      {data.manualInstructions && (data.payment?.provider ?? provider) === "manual" && owes && (
        <section className="space-y-1 rounded-lg border border-border bg-card p-4">
          <p className="font-semibold text-[13.5px]">{translate("order.payment.manualTitle")}</p>
          <p className="whitespace-pre-line text-[12.5px] leading-relaxed">
            {data.manualInstructions}
          </p>
        </section>
      )}
      {/* Where to finish paying is shown while there is paying to finish. An
          intent keeps its page's address after it settles, and the card used
          to stay on a completed order with "Open the payment page" as the
          screen's main button. */}
      {data.payment
        ? PAYING.includes(phase) && (
            <PaymentHandoff
              onPaid={polling.restart}
              orderId={data.id}
              owes={owes}
              payment={data.payment}
            />
          )
        : payable && (
            <section className="space-y-3 rounded-lg border border-border bg-card p-4">
              <div>
                <p className="font-semibold text-[13.5px]">{translate("order.payment.title")}</p>
                <p className="mt-1 text-[12.5px] text-muted-foreground leading-relaxed">
                  {choices.length > 0
                    ? translate("order.payment.description")
                    : translate("order.payment.noMethod")}
                </p>
              </div>
              {/* The methods come from the server, priced in this order's
                currency, so an arrival from the order list, a reload without the
                checkout's query string, or a second tab can all still pay. */}
              {choices.length > 0 && (
                <OrderMethodPicker
                  choices={choices}
                  chosen={provider}
                  disabled={busy}
                  onChange={setChosenProvider}
                />
              )}
              {saveable && (
                <label
                  className="flex cursor-pointer items-start gap-3 text-[13px]"
                  htmlFor="order-save-method"
                >
                  <Checkbox
                    checked={saveMethod}
                    id="order-save-method"
                    className="mt-0.5"
                    disabled={busy}
                    onCheckedChange={(checked) => setSaveMethod(checked === true)}
                  />
                  <span className="space-y-0.5">
                    <span className="block font-medium">
                      {translate("order.payment.saveMethod")}
                    </span>
                    <span className="block text-muted-foreground text-[12.5px]">
                      {translate("order.payment.saveMethodHint")}
                    </span>
                  </span>
                </label>
              )}
              {choices.length > 0 && (
                <Button
                  className="w-full"
                  disabled={busy || !provider}
                  onClick={startPayment}
                  size="lg"
                >
                  {busy && autoPay
                    ? translate("order.payment.autoStarting")
                    : translate("order.payment.start")}
                </Button>
              )}
              {/* Straight from the checkout, whose button already said "Pay": the
                method is the one chosen there, so the payment starts without a
                second tap. A card that could be saved is left to the customer,
                because keeping it is a decision this page still has to ask. */}
              {autoPay && Boolean(chosenChoice) && !saveable && (
                <AutoStart onStart={startPayment} />
              )}
            </section>
          )}

      {/* A payment left half-finished can be started again for as long as the
          order is one the API would still cancel — which is exactly the window in
          which money has not moved against it. Starting it is idempotent per
          order and provider, so this resumes the intent that exists rather than
          opening a second one, and the retry carries a new key because the last
          attempt ended in an answer rather than in silence. */}
      {data.payment && payable && provider && !paysInPlace && (
        <Button className="w-full" disabled={busy} onClick={startPayment} size="lg">
          {translate("order.payment.retry")}
        </Button>
      )}

      {/* Provisioning that finished is what "ready" above already says. */}
      {data.fulfillment && data.fulfillment.status !== "succeeded" && (
        <FulfillmentNote fulfillment={data.fulfillment} />
      )}

      {/* A free order — a trial — has no sums to show but zeros. */}
      {!free && (
        <section className="space-y-2">
          <SectionLabel>{translate("order.amounts.title")}</SectionLabel>
          <div className="rounded-xl border border-border bg-card p-4">
            <OrderAmounts order={data} payable={payable} />
          </div>
        </section>
      )}

      {(data.state === "paid" ||
        data.state === "fulfilled" ||
        data.state === "partially_refunded") && <TaxReceiptLink orderId={params.orderId} />}

      {data.refunds && data.refunds.length > 0 && (
        <section className="space-y-2">
          <SectionLabel>{translate("order.refunds")}</SectionLabel>
          <RefundList refunds={data.refunds} />
        </section>
      )}

      <div className="space-y-2">
        {!PAYING.includes(phase) && data.payment?.receiptUrl && (
          <Button asChild className="w-full" size="lg" variant="outline">
            <a href={data.payment.receiptUrl} rel="noopener noreferrer" target="_blank">
              {translate("order.receipt")}
            </a>
          </Button>
        )}

        {checkable && (
          <>
            <Button
              className="w-full"
              disabled={busy}
              onClick={refresh}
              size="lg"
              variant="outline"
            >
              <RefreshCw aria-hidden />
              {translate("order.refresh")}
            </Button>
            <p className="px-1 text-center text-[11.5px] text-subtle-foreground leading-relaxed">
              {translate("order.refreshHint")}
            </p>
          </>
        )}

        {!done && data.subscriptionId && (
          <Button asChild className="w-full" size="lg" variant="outline">
            <Link href={`/account/subscriptions/${data.subscriptionId}`}>
              {translate("order.viewSubscription")}
            </Link>
          </Button>
        )}

        {CANCELLABLE.includes(data.state) && (
          <Button
            className="w-full"
            disabled={busy}
            onClick={() => setCancelling(true)}
            size="lg"
            variant="destructive-outline"
          >
            {translate("order.cancel")}
          </Button>
        )}
      </div>

      <ConfirmDialog
        cancelLabel={translate("actions.cancel")}
        confirmLabel={translate("order.cancel")}
        description={translate("order.cancelDescription")}
        destructive
        onConfirm={cancel}
        onOpenChange={setCancelling}
        open={cancelling}
        pending={busy}
        title={translate("order.cancel")}
      />
    </div>
  );
}

/**
 * Which method settles this order.
 *
 * The list is the server's, already filtered to what can take this order's
 * currency and priced at what the order still owes, so every option shown is
 * one the payment route will accept.
 */
function OrderMethodPicker({
  choices,
  chosen,
  disabled,
  onChange,
}: {
  choices: PaymentChoice[];
  chosen: string;
  disabled: boolean;
  onChange: (provider: string) => void;
}) {
  const translate = useTranslations("account.commerce");
  const money = useMoney();
  const copy = useChoiceCopy();
  return (
    <fieldset className="space-y-2">
      <legend className="sr-only">{translate("checkout.provider.title")}</legend>
      {choices.map((choice, index) => (
        <PaymentMethodOption
          checked={chosen === choiceKey(choice)}
          choice={choice}
          disabled={disabled}
          index={index}
          key={choiceKey(choice)}
          name="order-provider"
          onChange={() => onChange(choiceKey(choice))}
          trailing={
            choice.amountMinor !== undefined ? (
              <span className="font-medium text-[13px]" data-numeric>
                {money(choice.amountMinor, choice.currency)}
              </span>
            ) : undefined
          }
        >
          <span className="block font-semibold text-[15px]">{copy(choice).label}</span>
          {copy(choice).description && (
            <span className="block text-[12.5px] text-muted-foreground">
              {copy(choice).description}
            </span>
          )}
        </PaymentMethodOption>
      ))}
    </fieldset>
  );
}
