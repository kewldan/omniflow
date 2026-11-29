"use client";

import { Button } from "@omniflow/ui/button";
import { ConfirmDialog } from "@omniflow/ui/confirm-dialog";
import { Input } from "@omniflow/ui/input";
import { toast } from "@omniflow/ui/toast";
import {
  ArrowLeftRight,
  Check,
  KeyRound,
  Link2,
  Pencil,
  Receipt,
  RefreshCw,
  Route,
  ShoppingBag,
  Smartphone,
  X,
} from "lucide-react";
import Link from "next/link";
import { useParams } from "next/navigation";
import { useTranslations } from "next-intl";
import { type ReactNode, useEffect, useRef, useState } from "react";
import useSWR from "swr";
import { HubNav, type HubNavItem } from "@/components/account/account/hub-nav";
import { ActionRow } from "@/components/account/action-row";
import { CloseSubscription } from "@/components/account/commerce/close-subscription";
import { DailyBillingCard } from "@/components/account/commerce/daily-billing";
import { DeviceLimit } from "@/components/account/commerce/device-limit";
import { useRenewHref } from "@/components/account/commerce/renew-href";
import { SquadAddons } from "@/components/account/commerce/squad-addons";
import { SubscriptionAddons } from "@/components/account/commerce/subscription-addons";
import { TrafficPackage } from "@/components/account/commerce/traffic-package";
import { TrafficReset } from "@/components/account/commerce/traffic-reset";
import { useNavFacts } from "@/components/account/nav-facts";
import { ReauthNotice, useReauthentication } from "@/components/account/reauth";
import { AccountNotice, ListSkeleton, SectionLabel } from "@/components/account/state";
import {
  type AccountSubscription,
  heroActions,
  SubscriptionStatus,
  TrafficMeter,
} from "@/components/account/subscription-card";
import { useAccount } from "@/lib/account-session";
import { ApiError, apiFetch, fetcher } from "@/lib/api";
import { useSelectedSubscription } from "@/lib/selected-subscription";
import { useSmartEnabled } from "@/lib/smart-enabled";

/**
 * One subscription and everything that can be done to it.
 *
 * The page answers, in this order: what state it is in, what to do about that
 * now, what it consists of and where each part is changed, what can be added
 * to it, and the two things that take something away. It used to lead with
 * "Connect" whatever the state — a subscription two days from its end could
 * not be renewed from its own page — and half of it was two red panels for
 * actions a customer takes once a year, if ever.
 */
export default function SubscriptionPage() {
  const translate = useTranslations("account");
  const params = useParams<{ subscriptionId: string }>();
  const key = `/v1/account/subscriptions/${params.subscriptionId}`;
  const page = `/account/subscriptions/${params.subscriptionId}`;
  const { data, error, isLoading, mutate } = useSWR<AccountSubscription, ApiError>(key, fetcher);
  const { session } = useAccount();
  const smart = useSmartEnabled();
  const facts = useNavFacts();

  // The devices screen shows the subscription the customer was last looking
  // at; somebody who opens it from here means this one.
  const [, select] = useSelectedSubscription();
  const id = data?.id;
  useEffect(() => {
    if (id) {
      select(id);
    }
  }, [id, select]);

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

  const { devices } = data;
  const parts: HubNavItem[] = [
    {
      href: "/account/store",
      icon: ArrowLeftRight,
      label: translate("subscription.changePlan"),
      value: data.plan,
    },
    {
      href: "/account/devices",
      icon: Smartphone,
      label: translate("nav.devices"),
      value:
        devices.unlimited || !devices.limit
          ? String(devices.used)
          : `${devices.used} / ${devices.limit}`,
    },
    ...(smart && data.provisioned
      ? [{ href: `${page}/servers`, icon: Route, label: translate("nav.servers") }]
      : []),
    ...(facts.renewal
      ? [{ href: "/account/renewal", icon: RefreshCw, label: translate("nav.renewal") }]
      : []),
  ];
  // What can be added to or changed in the subscription part-way through a
  // period. Each card hides itself where the plan does not sell it, so on an
  // installation without add-ons this is nothing at all.
  const capacity = (
    <>
      <SubscriptionAddons onBought={() => void mutate()} subscriptionId={data.id} />
      <TrafficReset onReset={() => void mutate()} subscriptionId={data.id} />
      <DailyBillingCard onChanged={() => void mutate()} subscriptionId={data.id} />
      <TrafficPackage onChanged={() => void mutate()} subscriptionId={data.id} />
      <DeviceLimit onChanged={() => void mutate()} subscriptionId={data.id} />
      <SquadAddons onChanged={() => void mutate()} subscriptionId={data.id} />
    </>
  );
  // Out of traffic: more traffic is the remedy, so it comes before the menu.
  const starved = data.phase === "limited";

  return (
    <div className="animate-step-in space-y-5">
      <section className="space-y-4 rounded-xl border border-border bg-card p-4">
        <SubscriptionName
          current={data.label}
          onRenamed={() => void mutate()}
          plan={data.plan}
          subscriptionId={data.id}
        />
        <SubscriptionStatus subscription={data} />
        <TrafficMeter traffic={data.traffic} />
      </section>

      <Actions page={page} subscription={data} />

      {starved && capacity}

      <SectionLabel>{translate("subscription.planSection")}</SectionLabel>
      <HubNav items={parts} label={translate("subscription.planSection")} />

      {!starved && capacity}

      {/* Not provisioned yet and the customer's only one: nothing to take away. */}
      {(data.provisioned || data.slot > 1) && (
        <>
          <SectionLabel>{translate("subscription.access")}</SectionLabel>
          {/* The stale-session case is explained before either row is pressed, so
            the customer is not sent through a confirmation only to be refused. */}
          {(session?.session.reauthenticationRequired ?? false) && <ReauthNotice />}
          <ul className="divide-y divide-border overflow-hidden rounded-xl border border-border bg-card">
            {/* Rotating a link is only meaningful for a provisioned subscription. */}
            {data.provisioned && (
              <li>
                <RotateLink subscriptionId={data.id} />
              </li>
            )}
            {/* Only an additional subscription can be closed; the first one is what
              every single-subscription screen resolves to. */}
            {data.slot > 1 && (
              <li>
                <CloseSubscription subscriptionId={data.id} />
              </li>
            )}
          </ul>
        </>
      )}
    </div>
  );
}

/**
 * What to do now, by the subscription's state — the same order the dashboard
 * uses: paying leads when the end is near, connecting when it is not. The page
 * led with "Connect" always, and renewing from here meant leaving for the shop.
 */
function Actions({ page, subscription }: { page: string; subscription: AccountSubscription }) {
  const translate = useTranslations("account");
  const { data: overview } = useSWR<{ subscriptions: unknown[] }, ApiError>(
    "/v1/account/overview",
    fetcher,
    { revalidateOnFocus: false },
  );
  const renewHref = useRenewHref(subscription, (overview?.subscriptions.length ?? 0) > 1);

  const known: Record<string, { href: string; icon: ReactNode; label: string } | undefined> = {
    browse: {
      href: "/account/store",
      icon: <ShoppingBag aria-hidden />,
      label: translate("subscription.browsePlans"),
    },
    connect: {
      href: `${page}/connect`,
      icon: <KeyRound aria-hidden />,
      label: translate(
        subscription.devices.used > 0 ? "subscription.connectAnother" : "subscription.connect",
      ),
    },
    pay: {
      href: `/account/orders/${subscription.pendingOrderId}`,
      icon: <Receipt aria-hidden />,
      label: translate("subscription.openOrder"),
    },
    renew: {
      href: renewHref,
      icon: <ShoppingBag aria-hidden />,
      label: translate("subscription.renew"),
    },
  };
  // "Manage" is this page, and "add traffic" is the cards below it.
  const actions = heroActions(subscription).flatMap((action) => known[action] ?? []);
  if (actions.length === 0) {
    return null;
  }

  return (
    <div className="space-y-2">
      {actions.map((action, index) => (
        <Button
          asChild
          className="w-full"
          key={action.href}
          size="lg"
          variant={index === 0 ? "default" : "secondary"}
        >
          <Link href={action.href}>
            {action.icon}
            {action.label}
          </Link>
        </Button>
      ))}
    </div>
  );
}

/**
 * The subscription's name, renamed in place.
 *
 * The name is the page's heading and a pencil beside it; the field appears
 * where the name was. It used to be a card of its own with a label and a save
 * button, permanently open, for something done once.
 */
function SubscriptionName({
  current,
  onRenamed,
  plan,
  subscriptionId,
}: {
  current: string;
  onRenamed: () => void;
  plan: string;
  subscriptionId: string;
}) {
  const translate = useTranslations("account");
  const [draft, setDraft] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const label = draft?.trim() ?? "";

  async function save() {
    // The same name is not a change; the field just closes.
    if (label === current) {
      setDraft(null);
      return;
    }
    setBusy(true);
    try {
      await apiFetch(`/v1/account/subscriptions/${subscriptionId}`, {
        body: JSON.stringify({ label }),
        method: "PATCH",
      });
      onRenamed();
      setDraft(null);
      toast.success(translate("subscription.renamed"));
    } catch (renameError) {
      toast.error((renameError as ApiError).message);
    } finally {
      setBusy(false);
    }
  }

  if (draft === null) {
    return (
      <div className="flex items-center gap-2">
        <h1 className="min-w-0 truncate font-semibold text-[19px] tracking-[-0.02em]">{current}</h1>
        <Button
          aria-label={translate("subscription.rename")}
          className="shrink-0"
          onClick={() => setDraft(current)}
          size="icon-sm"
          title={translate("subscription.rename")}
          variant="ghost"
        >
          <Pencil aria-hidden />
        </Button>
        <span className="ml-auto shrink-0 text-[12.5px] text-subtle-foreground">{plan}</span>
      </div>
    );
  }
  return (
    <form
      className="flex items-center gap-2"
      onSubmit={(event) => {
        event.preventDefault();
        void save();
      }}
    >
      <Input
        aria-label={translate("subscription.name")}
        autoFocus
        maxLength={40}
        onChange={(event) => setDraft(event.target.value)}
        onKeyDown={(event) => {
          if (event.key === "Escape") {
            setDraft(null);
          }
        }}
        value={draft}
      />
      <Button
        aria-label={translate("actions.save")}
        disabled={busy || label === ""}
        size="icon"
        type="submit"
      >
        <Check aria-hidden />
      </Button>
      <Button
        aria-label={translate("actions.cancel")}
        disabled={busy}
        onClick={() => setDraft(null)}
        size="icon"
        type="button"
        variant="ghost"
      >
        <X aria-hidden />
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
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const [rotated, setRotated] = useState<string | null>(null);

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
    <>
      <ActionRow
        description={translate("subscription.rotateHint")}
        disabled={busy}
        icon={Link2}
        label={translate("subscription.rotate")}
        onPress={() => setOpen(true)}
      />

      {rotated && (
        <p className="border-border border-t px-4 py-3 text-[12.5px] leading-relaxed">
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
    </>
  );
}
