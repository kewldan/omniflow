"use client";

import { zodResolver } from "@hookform/resolvers/zod";
import { Button } from "@omniflow/ui/button";
import { ConfirmDialog } from "@omniflow/ui/confirm-dialog";
import { Input } from "@omniflow/ui/input";
import { toast } from "@omniflow/ui/toast";
import { RefreshCw, TriangleAlert } from "lucide-react";
import Link from "next/link";
import { useParams } from "next/navigation";
import { useTranslations } from "next-intl";
import { useRef, useState } from "react";
import { useForm } from "react-hook-form";
import useSWR from "swr";
import * as z from "zod/mini";
import { CloseSubscription } from "@/components/account/commerce/close-subscription";
import { DailyBillingCard } from "@/components/account/commerce/daily-billing";
import { DeviceLimit } from "@/components/account/commerce/device-limit";
import { SquadAddons } from "@/components/account/commerce/squad-addons";
import { SubscriptionAddons } from "@/components/account/commerce/subscription-addons";
import { TrafficPackage } from "@/components/account/commerce/traffic-package";
import { TrafficReset } from "@/components/account/commerce/traffic-reset";
import { ReauthNotice, useReauthentication } from "@/components/account/reauth";
import { SmartSubscriptionEntry } from "@/components/account/smart-subscription-entry";
import { AccountNotice, ListSkeleton, SectionLabel } from "@/components/account/state";
import {
  type AccountSubscription,
  primaryAction,
  SubscriptionStatus,
  TrafficMeter,
} from "@/components/account/subscription-card";
import { FormField } from "@/components/forms/field";
import { useAccount } from "@/lib/account-session";
import { ApiError, apiFetch, fetcher } from "@/lib/api";
import { issue, requiredText } from "@/lib/form-schema";

/**
 * One subscription in detail: what it is, what it is called, and the one
 * destructive control that belongs to it.
 */
export default function SubscriptionPage() {
  const translate = useTranslations("account");
  const params = useParams<{ subscriptionId: string }>();
  const key = `/v1/account/subscriptions/${params.subscriptionId}`;
  const page = `/account/subscriptions/${params.subscriptionId}`;
  const { data, error, isLoading, mutate } = useSWR<AccountSubscription, ApiError>(key, fetcher);

  if (isLoading) {
    return <ListSkeleton rows={2} />;
  }
  if (error || !data) {
    return (
      <AccountNotice
        description={translate("states.errorDescription")}
        title={translate("states.error")}
        variant="danger"
      />
    );
  }

  return (
    <div className="animate-step-in space-y-5">
      <section className="space-y-4 rounded-lg border border-border bg-card p-4">
        <div className="flex items-baseline justify-between gap-3">
          <h1 className="font-semibold text-[19px] tracking-[-0.02em]">{data.label}</h1>
          <span className="text-[12.5px] text-subtle-foreground">{data.plan}</span>
        </div>
        <SubscriptionStatus subscription={data} />
        <TrafficMeter traffic={data.traffic} />
      </section>

      {/* The same decision the dashboard card makes: Connect only for a
          subscription that can be connected, the order for one waiting to be
          paid, the store for one that has lapsed or was never provisioned. */}
      <PrimaryAction page={page} subscription={data} />

      <SmartSubscriptionEntry provisioned={data.provisioned} subscriptionId={data.id} />

      <SubscriptionAddons onBought={() => void mutate()} subscriptionId={data.id} />
      <TrafficReset onReset={() => void mutate()} subscriptionId={data.id} />
      <DailyBillingCard onChanged={() => void mutate()} subscriptionId={data.id} />
      <TrafficPackage onChanged={() => void mutate()} subscriptionId={data.id} />
      <DeviceLimit onChanged={() => void mutate()} subscriptionId={data.id} />
      <SquadAddons onChanged={() => void mutate()} subscriptionId={data.id} />

      <RenameForm current={data.label} onRenamed={mutate} subscriptionId={data.id} />
      {/* Rotating a link is only meaningful for a provisioned subscription. */}
      {data.provisioned && <RotateLink subscriptionId={data.id} />}
      {/* Only an additional subscription can be closed; the first one is what
          every single-subscription screen resolves to. */}
      {data.slot > 1 && <CloseSubscription subscriptionId={data.id} />}
    </div>
  );
}

function PrimaryAction({
  page,
  subscription,
}: {
  page: string;
  subscription: AccountSubscription;
}) {
  const translate = useTranslations("account");
  switch (primaryAction(subscription)) {
    case "pay":
      return (
        <Button asChild className="w-full" size="lg">
          <Link href={`/account/orders/${subscription.pendingOrderId}`}>
            {translate("subscription.openOrder")}
          </Link>
        </Button>
      );
    case "connect":
      return (
        <Button asChild className="w-full" size="lg">
          <Link href={`${page}/connect`}>{translate("subscription.connect")}</Link>
        </Button>
      );
    case "renew":
      return (
        <Button asChild className="w-full" size="lg">
          <Link href="/account/store">{translate("subscription.renew")}</Link>
        </Button>
      );
    default:
      return (
        <Button asChild className="w-full" size="lg">
          <Link href="/account/store">{translate("subscription.browsePlans")}</Link>
        </Button>
      );
  }
}

const renameSchema = z.object({ label: requiredText(40) });
type RenameValues = z.infer<typeof renameSchema>;

/** The customer's own name for a subscription, which every screen then uses. */
function RenameForm({
  current,
  onRenamed,
  subscriptionId,
}: {
  current: string;
  onRenamed: () => void;
  subscriptionId: string;
}) {
  const translate = useTranslations("account");
  const { formState, handleSubmit, register, reset, setError } = useForm<RenameValues>({
    defaultValues: { label: current },
    resolver: zodResolver(renameSchema),
  });

  async function submit(values: RenameValues) {
    const label = values.label.trim();
    // Said on the field rather than by a button that silently refuses: the
    // customer pressed save, so they are told why nothing happened.
    if (label === current) {
      setError("label", { message: issue("unchanged") });
      return;
    }
    try {
      await apiFetch(`/v1/account/subscriptions/${subscriptionId}`, {
        body: JSON.stringify({ label }),
        method: "PATCH",
      });
      reset({ label });
      onRenamed();
      toast.success(translate("subscription.renamed"));
    } catch (renameError) {
      toast.error((renameError as ApiError).message);
    }
  }

  return (
    <form
      className="space-y-3 rounded-lg border border-border bg-card p-4"
      noValidate
      onSubmit={handleSubmit(submit)}
    >
      <FormField error={formState.errors.label?.message} label={translate("subscription.name")}>
        {(props) => <Input {...props} maxLength={40} {...register("label")} />}
      </FormField>
      <Button disabled={formState.isSubmitting} size="sm" type="submit">
        {translate("actions.save")}
      </Button>
    </form>
  );
}

/**
 * Link rotation.
 *
 * This is the most destructive thing a customer can do to a working setup, so it
 * is behind a typed confirmation as well as a dialog, and the copy says plainly
 * what breaks. It is also the only remedy when a link has leaked, which is why
 * it is here and not hidden in support.
 */
function RotateLink({ subscriptionId }: { subscriptionId: string }) {
  const translate = useTranslations("account");
  const { session } = useAccount();
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const [rotated, setRotated] = useState<string | null>(null);

  const needsReauth = session?.session.reauthenticationRequired ?? false;
  const { redirectIfRequired } = useReauthentication();
  // One rotation per confirmation. A rotation invalidates every device's
  // link, so a submit that ran twice — a double press, a dialog re-firing its
  // confirm while the request was in flight — would invalidate the link the
  // customer was just handed. The ref closes the window between the press
  // and the busy state catching up with it.
  const inFlight = useRef(false);

  async function rotate() {
    if (inFlight.current) {
      return;
    }
    inFlight.current = true;
    setBusy(true);
    try {
      const result = await apiFetch<{ subscriptionUrl: string }>(
        `/v1/account/subscriptions/${subscriptionId}/rotate-link`,
        { body: JSON.stringify({ confirm: true }), method: "POST" },
      );
      setRotated(result.subscriptionUrl);
      toast.success(translate("subscription.rotated"));
    } catch (rotateError) {
      // A rotation that was performed but whose answer was lost in transit
      // has still happened; the customer is told to fetch the link from the
      // connect screen rather than being prompted to rotate a third time.
      if (!redirectIfRequired(rotateError)) {
        toast.error(
          rotateError instanceof ApiError
            ? rotateError.message
            : translate("subscription.rotateUnconfirmed"),
        );
      }
    } finally {
      inFlight.current = false;
      setBusy(false);
      setOpen(false);
    }
  }

  return (
    <section className="space-y-3">
      <SectionLabel>{translate("subscription.security")}</SectionLabel>
      <div className="flex items-start gap-3 rounded-xl border border-destructive/40 bg-card p-4">
        <span className="flex size-9 shrink-0 items-center justify-center rounded-md bg-destructive/10">
          <TriangleAlert aria-hidden className="size-[18px] text-destructive" />
        </span>
        <p className="text-[13px] text-muted-foreground leading-relaxed">
          {translate("subscription.rotateWarning")}
        </p>
      </div>

      {/* The stale-session case is explained before the button is pressed, so the
          customer is not sent through a confirmation only to be refused. */}
      {needsReauth && <ReauthNotice />}

      <Button
        className="w-full"
        disabled={busy}
        onClick={() => setOpen(true)}
        size="lg"
        variant="destructive-outline"
      >
        <RefreshCw aria-hidden />
        {translate("subscription.rotate")}
      </Button>

      {rotated && (
        <p className="rounded-lg border border-border bg-card p-4 text-[12.5px] leading-relaxed">
          {translate("subscription.rotatedHint")}
        </p>
      )}

      <ConfirmDialog
        cancelLabel={translate("actions.cancel")}
        confirmationPhrase={translate("subscription.rotatePhrase")}
        confirmationPrompt={translate("subscription.rotatePrompt")}
        confirmLabel={translate("subscription.rotate")}
        description={translate("subscription.rotateWarning")}
        destructive
        onConfirm={rotate}
        onOpenChange={setOpen}
        open={open}
        pending={busy}
        title={translate("subscription.rotate")}
      />
    </section>
  );
}
