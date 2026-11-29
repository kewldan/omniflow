"use client";

import { Button } from "@omniflow/ui/button";
import { ConfirmDialog } from "@omniflow/ui/confirm-dialog";
import { Input } from "@omniflow/ui/input";
import { toast } from "@omniflow/ui/toast";
import { Unplug } from "lucide-react";
import Link from "next/link";
import { useFormatter, useTranslations } from "next-intl";
import { useState } from "react";
import useSWR from "swr";

import { DeviceFrameArt } from "@/components/account/device-frame";
import { ReauthNotice, useReauthentication } from "@/components/account/reauth";
import { AccountNotice, ListSkeleton, SectionLabel } from "@/components/account/state";
import type { AccountSubscription } from "@/components/account/subscription-card";
import { useAccount } from "@/lib/account-session";
import { type ApiError, apiFetch, fetcher } from "@/lib/api";
import { systemLabel } from "@/lib/client-apps";
import { deviceFrame } from "@/lib/device-frame";

type Device = {
  handle: string;
  /** The model as the client reported it; often a build code, "SM-S938B". */
  name?: string;
  /** The retail name behind that code, "Galaxy S25 Ultra", when it is known. */
  modelName?: string;
  platform?: string;
  /** The system version as the client reported it. */
  osVersion?: string;
  /** The VPN client and its version, "Happ 4.12.0". */
  app?: string;
  /** When the device was first registered; absent when the panel does not say. */
  firstSeen?: string;
  lastSeen: string;
  /** The customer's own name for the device. */
  alias?: string;
};

/** How many places the line-up at the top draws; the count under it has the rest. */
const LINEUP = 5;

/**
 * A subscription's connected devices, with renaming and removal.
 *
 * Each device is drawn as what it is — the model its client reported, read into
 * a silhouette by `deviceFrame` — so a customer recognises their own phone
 * before they read its name. The line-up at the top is the subscription's
 * places: the devices in them, then the free ones as dashed outlines that lead
 * to connecting another.
 */
export function DeviceList({ subscription }: { subscription: AccountSubscription }) {
  const translate = useTranslations("account");
  const format = useFormatter();
  const key = `/v1/account/subscriptions/${subscription.id}/devices`;
  const { data, error, isLoading, mutate } = useSWR<{ items: Device[] }, ApiError>(key, fetcher);
  const [pendingHandle, setPendingHandle] = useState<string | null>(null);
  const [removeAllOpen, setRemoveAllOpen] = useState(false);
  const [renaming, setRenaming] = useState<string | null>(null);
  const [aliasDraft, setAliasDraft] = useState("");
  const [busy, setBusy] = useState(false);
  const { session } = useAccount();
  const { redirectIfRequired } = useReauthentication();
  const needsReauth = session?.session.reauthenticationRequired ?? false;

  async function removeDevice(handle: string) {
    setBusy(true);
    try {
      await apiFetch(`${key}/${encodeURIComponent(handle)}`, { method: "DELETE" });
      await mutate();
      toast.success(translate("devices.removed"));
    } catch (removeError) {
      toast.error((removeError as ApiError).message);
    } finally {
      setBusy(false);
      setPendingHandle(null);
    }
  }

  async function rename(handle: string) {
    setBusy(true);
    try {
      await apiFetch(`${key}/${encodeURIComponent(handle)}`, {
        body: JSON.stringify({ alias: aliasDraft }),
        method: "PATCH",
      });
      await mutate();
      setRenaming(null);
      toast.success(translate("devices.renamed"));
    } catch (renameError) {
      toast.error((renameError as ApiError).message);
    } finally {
      setBusy(false);
    }
  }

  async function removeAll() {
    setBusy(true);
    try {
      await apiFetch(`${key}?confirm=true`, { method: "DELETE" });
      await mutate();
      toast.success(translate("devices.removedAll"));
    } catch (removeError) {
      // A stale session is a distinct outcome with a distinct remedy: the
      // customer is sent to sign in again and returned here.
      if (!redirectIfRequired(removeError)) {
        toast.error((removeError as ApiError).message);
      }
    } finally {
      setBusy(false);
      setRemoveAllOpen(false);
    }
  }

  if (isLoading) {
    return <ListSkeleton />;
  }
  if (error) {
    // A subscription that is not provisioned yet has no device list to read, and
    // the API says so with a 409. That is an ordinary stage of a new purchase,
    // not a failure, and reporting it as "something went wrong" is how the very
    // first screen a new customer opens tells them the product is broken.
    const pending = error.status === 409;
    const offline = error.status === 503;
    return (
      <AccountNotice
        description={
          pending
            ? translate("connect.provisioningDescription")
            : offline
              ? translate("states.upstreamDescription")
              : translate("states.errorDescription")
        }
        title={
          pending
            ? translate("connect.provisioning")
            : offline
              ? translate("states.upstream")
              : translate("states.error")
        }
        variant={offline || pending ? "offline" : "danger"}
      />
    );
  }

  const devices = data?.items ?? [];
  const day = (value: string) =>
    format.dateTime(new Date(value), { day: "numeric", month: "short" });
  const connect = `/account/subscriptions/${subscription.id}/connect`;
  // Places still empty; none to draw where the plan does not count them.
  const free = subscription.devices.unlimited
    ? 0
    : Math.max(0, (subscription.devices.limit ?? 0) - devices.length);
  const usage = subscription.devices.unlimited
    ? translate("subscription.devicesUnlimited", { used: devices.length })
    : translate("subscription.devicesUsed", {
        limit: subscription.devices.limit ?? 0,
        used: devices.length,
      });

  return (
    <div className="space-y-4">
      <div className="space-y-3 rounded-xl border border-border bg-card p-4">
        {(devices.length > 0 || free > 0) && (
          <div className="flex items-end justify-center gap-1">
            {devices.slice(0, LINEUP).map((device) => (
              <DeviceFrameArt
                className="shrink-0 animate-rise"
                frame={deviceFrame(device.platform, device.name)}
                key={device.handle}
                size={56}
              />
            ))}
            {Array.from(
              { length: Math.min(free, LINEUP - Math.min(devices.length, LINEUP)) },
              (_, index) => (
                <Link
                  aria-label={translate("devices.connect")}
                  className="shrink-0 rounded-lg"
                  href={connect}
                  // biome-ignore lint/suspicious/noArrayIndexKey: empty places have no identity
                  key={index}
                >
                  <DeviceFrameArt frame={deviceFrame("", "")} ghost size={56} />
                </Link>
              ),
            )}
          </div>
        )}
        <div className="flex items-baseline justify-between">
          <span className="font-bold text-[30px] leading-none tracking-[-0.04em]" data-numeric>
            {devices.length}
          </span>
          <span className="text-[12.5px] text-subtle-foreground">{usage}</span>
        </div>
      </div>
      <SectionLabel>{translate("devices.title")}</SectionLabel>

      {devices.length === 0 ? (
        <AccountNotice
          action={
            <Button asChild>
              <Link href={connect}>{translate("devices.connect")}</Link>
            </Button>
          }
          description={translate("devices.emptyDescription")}
          title={translate("devices.empty")}
        />
      ) : (
        // One grouped card with rows, rather than a separate box per device:
        // a stack of boxes read as a grid of squares.
        <ul className="divide-y divide-border overflow-hidden rounded-xl border border-border bg-card">
          {devices.map((device) => {
            return (
              <li className="flex animate-rise items-center gap-3 px-4 py-3" key={device.handle}>
                <DeviceFrameArt
                  className="shrink-0"
                  frame={deviceFrame(device.platform, device.name)}
                  size={56}
                />
                <div className="min-w-0 flex-1">
                  {renaming === device.handle ? (
                    <form
                      className="flex gap-2"
                      onSubmit={(event) => {
                        event.preventDefault();
                        void rename(device.handle);
                      }}
                    >
                      <Input
                        aria-label={translate("devices.alias")}
                        autoFocus
                        maxLength={40}
                        onChange={(event) => setAliasDraft(event.target.value)}
                        value={aliasDraft}
                      />
                      <Button disabled={busy} size="sm" type="submit">
                        {translate("devices.saveAlias")}
                      </Button>
                    </form>
                  ) : (
                    <button
                      className="block max-w-full truncate text-left font-semibold text-[15px] hover:underline"
                      onClick={() => {
                        setAliasDraft(device.alias ?? "");
                        setRenaming(device.handle);
                      }}
                      title={translate("devices.rename")}
                      type="button"
                    >
                      {device.alias ||
                        device.modelName ||
                        device.name ||
                        translate("devices.unknown")}
                    </button>
                  )}
                  {/* What tells two devices apart: the model, when a name of
                      the customer's own replaced it, then the system and the
                      client that runs on it. */}
                  <p className="mt-0.5 truncate text-[13px] text-muted-foreground">
                    {[
                      device.alias ? device.modelName || device.name : null,
                      systemLabel(device.platform, device.osVersion),
                      device.app,
                    ]
                      .filter(Boolean)
                      .join(" · ")}
                  </p>
                  {/* Dates, not timestamps: the customer needs to recognise
                      their own device, not to be handed a movement log. */}
                  <p className="truncate text-[12.5px] text-subtle-foreground">
                    {[
                      device.firstSeen
                        ? translate("devices.added", { date: day(device.firstSeen) })
                        : null,
                      translate("devices.active", { date: day(device.lastSeen) }),
                    ]
                      .filter(Boolean)
                      .join(" · ")}
                  </p>
                </div>
                {/* An icon, so the lines beside it have room to say which
                    device this is; the dialog that follows names the action. */}
                <Button
                  aria-label={translate("devices.remove")}
                  className="shrink-0"
                  disabled={busy}
                  onClick={() => setPendingHandle(device.handle)}
                  size="icon"
                  title={translate("devices.remove")}
                  variant="destructive-ghost"
                >
                  <Unplug aria-hidden />
                </Button>
              </li>
            );
          })}
        </ul>
      )}

      {devices.length > 1 && needsReauth && <ReauthNotice />}
      {devices.length > 1 && (
        // A quiet control: it is the rare, destructive one, and as a
        // full-width outlined button it outweighed everything above it.
        <Button
          className="mx-auto flex"
          disabled={busy}
          onClick={() => setRemoveAllOpen(true)}
          size="sm"
          variant="destructive-ghost"
        >
          {translate("devices.removeAll")}
        </Button>
      )}

      <p className="rounded-lg border border-border bg-card p-4 text-[12.5px] text-muted-foreground leading-relaxed">
        {translate("devices.hint")}
      </p>

      <ConfirmDialog
        cancelLabel={translate("actions.cancel")}
        confirmLabel={translate("devices.remove")}
        description={translate("devices.confirmRemoveDescription")}
        destructive
        onConfirm={() => pendingHandle && removeDevice(pendingHandle)}
        onOpenChange={(open) => !open && setPendingHandle(null)}
        open={pendingHandle !== null}
        pending={busy}
        title={translate("devices.confirmRemove")}
      />
      <ConfirmDialog
        cancelLabel={translate("actions.cancel")}
        confirmLabel={translate("devices.removeAll")}
        description={translate("devices.confirmRemoveAllDescription")}
        destructive
        onConfirm={removeAll}
        onOpenChange={setRemoveAllOpen}
        open={removeAllOpen}
        pending={busy}
        title={translate("devices.confirmRemoveAll")}
      />
    </div>
  );
}
