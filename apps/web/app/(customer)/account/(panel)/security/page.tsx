"use client";

import { Button } from "@omniflow/ui/button";
import { ConfirmDialog } from "@omniflow/ui/confirm-dialog";
import { toast } from "@omniflow/ui/toast";
import { LogOut, Monitor, RotateCw, Smartphone, Tablet } from "lucide-react";
import { useRouter, useSearchParams } from "next/navigation";
import { useTranslations } from "next-intl";
import { useEffect, useState } from "react";
import useSWR from "swr";

import { ActionRow } from "@/components/account/action-row";
import { AddSignInMethod } from "@/components/account/add-sign-in-method";
import { ProviderMark, providerName } from "@/components/account/provider-mark";
import { ReauthNotice, useReauthentication } from "@/components/account/reauth";
import { AccountNotice, ListSkeleton, SectionLabel } from "@/components/account/state";
import { Timestamp } from "@/components/intl/timestamp";
import { useAccount } from "@/lib/account-session";
import { type ApiError, apiFetch, fetcher } from "@/lib/api";
import { describeUserAgent, userAgentLabel } from "@/lib/user-agent";

type Session = {
  id: string;
  current: boolean;
  authMethod: "telegram" | "magic_link" | "oidc";
  authProvider?: string;
  ip?: string;
  userAgent?: string;
  createdAt: string;
  lastSeenAt: string;
};

type SecurityEvent = {
  id: string;
  event: string;
  ip?: string;
  occurredAt: string;
};

type SignInMethod = { id: string; provider: string; label: string; removable: boolean };

/** How many account events are listed before the rest are asked for. */
const RECENT_EVENTS = 5;

/**
 * The security screen.
 *
 * It exists to answer one question — is anybody else in my account — and to give
 * the customer the controls to act on the answer without contacting support.
 *
 * So a session is named by the device it is on, which is how a person tells
 * their own from a stranger's; how it signed in and from where is the second
 * line. The two controls for a suspected compromise are rows of a quiet menu
 * and not red buttons: most visits are to look, and the warning belongs to the
 * dialog each row opens.
 */
export default function SecurityPage() {
  const translate = useTranslations("account");
  return (
    <div className="animate-step-in space-y-5">
      <SectionLabel>{translate("security.sessions")}</SectionLabel>
      <Sessions />
      <SectionLabel>{translate("security.methods")}</SectionLabel>
      <SignInMethods />
      <SectionLabel>{translate("security.trouble")}</SectionLabel>
      <Trouble />
      <SectionLabel>{translate("security.events")}</SectionLabel>
      <Events />
    </div>
  );
}

/**
 * What to do when something looks wrong: sign out everywhere, and re-issue
 * every subscription's access link.
 *
 * Signing out everywhere ends this session too. It exists for a suspected
 * compromise, and sparing the session that pressed it would leave the attacker
 * in if they were the one holding it. Re-issuing the links is for a customer
 * who believes they leaked; each device then needs the new link, which is why
 * it asks first and needs a recent sign-in.
 */
function Trouble() {
  const translate = useTranslations("account");
  const router = useRouter();
  const [asking, setAsking] = useState<"signOut" | "links" | null>(null);
  const [busy, setBusy] = useState(false);
  const { redirectIfRequired } = useReauthentication();

  async function signOutEverywhere() {
    setBusy(true);
    try {
      await apiFetch("/v1/account/auth/logout-all", {
        body: JSON.stringify({ keepCurrent: false }),
        method: "POST",
      });
      router.push("/account/sign-in?signedOut=1");
    } catch (signOutError) {
      toast.error((signOutError as ApiError).message);
      setBusy(false);
      setAsking(null);
    }
  }

  async function reissue() {
    setBusy(true);
    try {
      const result = await apiFetch<{ rotated: number; coolingDown: number }>(
        "/v1/account/subscriptions/rotate-links",
        { body: JSON.stringify({ confirm: true }), method: "POST" },
      );
      toast.success(
        translate("security.linksReissued", {
          coolingDown: result.coolingDown,
          rotated: result.rotated,
        }),
      );
    } catch (reissueError) {
      if (!redirectIfRequired(reissueError)) {
        toast.error((reissueError as ApiError).message);
      }
    } finally {
      setBusy(false);
      setAsking(null);
    }
  }

  return (
    <>
      <div className="divide-y divide-border overflow-hidden rounded-xl border border-border bg-card">
        <ActionRow
          description={translate("security.endAllHint")}
          disabled={busy}
          icon={LogOut}
          label={translate("security.endAll")}
          onPress={() => setAsking("signOut")}
        />
        <ActionRow
          description={translate("security.linksHint")}
          disabled={busy}
          icon={RotateCw}
          label={translate("security.linksReissue")}
          onPress={() => setAsking("links")}
        />
      </div>
      <ConfirmDialog
        cancelLabel={translate("actions.cancel")}
        confirmLabel={translate("security.endAll")}
        description={translate("security.endAllDescription")}
        destructive
        onConfirm={signOutEverywhere}
        onOpenChange={(open) => !open && setAsking(null)}
        open={asking === "signOut"}
        pending={busy}
        title={translate("security.endAll")}
      />
      <ConfirmDialog
        cancelLabel={translate("actions.cancel")}
        confirmLabel={translate("security.linksReissue")}
        description={translate("security.linksConfirm")}
        destructive
        onConfirm={reissue}
        onOpenChange={(open) => !open && setAsking(null)}
        open={asking === "links"}
        pending={busy}
        title={translate("security.linksReissue")}
      />
    </>
  );
}

function Sessions() {
  const translate = useTranslations("account");
  const { data, error, isLoading, mutate } = useSWR<{ items: Session[] }, ApiError>(
    "/v1/account/sessions",
    fetcher,
  );
  const [busy, setBusy] = useState(false);

  async function revoke(id: string) {
    setBusy(true);
    try {
      await apiFetch(`/v1/account/sessions/${id}`, { method: "DELETE" });
      await mutate();
      toast.success(translate("security.sessionEnded"));
    } catch (revokeError) {
      toast.error((revokeError as ApiError).message);
    } finally {
      setBusy(false);
    }
  }

  if (isLoading) {
    return <ListSkeleton rows={2} />;
  }
  if (error) {
    return (
      <AccountNotice
        description={translate("states.errorDescription")}
        title={translate("states.error")}
        variant="danger"
      />
    );
  }

  return (
    <ul className="divide-y divide-border overflow-hidden rounded-xl border border-border bg-card">
      {(data?.items ?? []).map((session) => {
        // The same reading of the browser's own line the operator panel
        // makes of its sessions: a family and a system, no versions.
        const agent = describeUserAgent(session.userAgent);
        const device = userAgentLabel(session.userAgent);
        const Icon = agent.system === "iPad" ? Tablet : agent.mobile ? Smartphone : Monitor;
        const method = translate(`profile.method.${session.authMethod}`, {
          provider: session.authProvider ?? "",
        });
        return (
          <li className="flex items-center gap-3 px-4 py-3.5" key={session.id}>
            <span
              className={
                session.current
                  ? "flex size-9 shrink-0 items-center justify-center rounded-full bg-success/12 text-success"
                  : "flex size-9 shrink-0 items-center justify-center rounded-full bg-muted text-muted-foreground"
              }
            >
              <Icon aria-hidden className="size-4" />
            </span>
            <div className="min-w-0 flex-1">
              {/* The device when the browser said what it is; how the session
                  signed in when it did not. */}
              <p className="truncate font-medium text-[14px]">{device ?? method}</p>
              <p className="mt-0.5 text-[12px] text-subtle-foreground leading-snug">
                {session.current ? (
                  translate("security.current")
                ) : (
                  <Timestamp value={session.lastSeenAt} />
                )}
                {device ? ` · ${method}` : ""}
                {session.ip ? ` · ${session.ip}` : ""}
              </p>
            </div>
            {!session.current && (
              <Button
                disabled={busy}
                onClick={() => revoke(session.id)}
                size="sm"
                variant="outline"
              >
                {translate("security.end")}
              </Button>
            )}
          </li>
        );
      })}
    </ul>
  );
}

/**
 * The linked sign-in methods.
 *
 * The last one cannot be removed, and the panel disables the control rather than
 * letting the request fail — the reason is worth showing before the attempt, not
 * after it.
 */
function SignInMethods() {
  const translate = useTranslations("account");
  const { session } = useAccount();
  const { data, error, isLoading, mutate } = useSWR<{ items: SignInMethod[] }, ApiError>(
    "/v1/account/sign-in-methods",
    fetcher,
  );
  const [pending, setPending] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const { redirectIfRequired } = useReauthentication();
  const searchParams = useSearchParams();
  const router = useRouter();

  // Coming back from an OpenID Connect provider, the API redirects here with
  // the outcome in the query string. It is reported once and then removed, so
  // a reload does not repeat it.
  const linkedSlug = searchParams.get("linked");
  const linkError = searchParams.get("error");
  useEffect(() => {
    if (!linkedSlug && !linkError) {
      return;
    }
    if (linkedSlug) {
      toast.success(translate("security.methodLinked"));
    } else if (linkError) {
      const key = `security.linkErrors.${linkError}`;
      toast.error(
        translate.has(key) ? translate(key) : translate("security.linkErrors.link_failed"),
      );
    }
    router.replace("/account/security");
  }, [linkedSlug, linkError, router, translate]);

  async function unlink(id: string) {
    setBusy(true);
    try {
      await apiFetch(`/v1/account/sign-in-methods/${id}`, { method: "DELETE" });
      await mutate();
      toast.success(translate("security.methodRemoved"));
    } catch (unlinkError) {
      // A stale session is sent to sign in again and comes back here; every
      // other refusal is reported in place.
      if (!redirectIfRequired(unlinkError)) {
        toast.error((unlinkError as ApiError).message);
      }
    } finally {
      setBusy(false);
      setPending(null);
    }
  }

  if (isLoading) {
    return <ListSkeleton rows={1} />;
  }
  if (error) {
    return null;
  }

  const needsReauth = session?.session.reauthenticationRequired ?? false;
  return (
    <div className="space-y-2">
      {needsReauth && <ReauthNotice />}
      <ul className="divide-y divide-border overflow-hidden rounded-xl border border-border bg-card">
        {(data?.items ?? []).map((method) => (
          <li className="flex items-center gap-3 px-4 py-3.5" key={method.id}>
            <ProviderMark provider={method.provider} />
            <span className="flex-1 font-medium text-[14px]">
              {providerName(method.provider, method.label, translate("security.emailMethod"))}
            </span>
            {/* The last way in cannot be removed, so it is offered no button
                that would only ever be disabled; the line below says why. */}
            {method.removable && (
              <Button
                disabled={busy || needsReauth}
                onClick={() => setPending(method.id)}
                size="sm"
                variant="ghost"
              >
                {translate("security.unlink")}
              </Button>
            )}
          </li>
        ))}
      </ul>
      {(data?.items ?? []).some((method) => !method.removable) && (
        <p className="px-1 text-[12.5px] text-subtle-foreground">
          {translate("security.lastMethodHint")}
        </p>
      )}
      <AddSignInMethod
        linkedProviders={(data?.items ?? []).map((method) => method.provider)}
        needsReauth={needsReauth}
        onLinked={() => mutate()}
      />

      <ConfirmDialog
        cancelLabel={translate("actions.cancel")}
        confirmLabel={translate("security.unlink")}
        description={translate("security.unlinkDescription")}
        destructive
        onConfirm={() => pending && unlink(pending)}
        onOpenChange={(open) => !open && setPending(null)}
        open={pending !== null}
        pending={busy}
        title={translate("security.unlink")}
      />
    </div>
  );
}

/**
 * The customer's own account history: the latest few events, each with the
 * address it came from, and the rest on request.
 */
function Events() {
  const translate = useTranslations("account");
  const [all, setAll] = useState(false);
  const { data, isLoading } = useSWR<{ items: SecurityEvent[] }, ApiError>(
    "/v1/account/security-events",
    fetcher,
  );

  if (isLoading) {
    return <ListSkeleton rows={2} />;
  }
  const events = data?.items ?? [];
  if (events.length === 0) {
    return (
      <p className="rounded-xl border border-border bg-card px-4 py-3 text-[13px] text-muted-foreground leading-relaxed">
        {translate("security.eventsEmptyDescription")}
      </p>
    );
  }
  const shown = all ? events : events.slice(0, RECENT_EVENTS);

  return (
    <div className="space-y-3">
      <ul className="divide-y divide-border overflow-hidden rounded-xl border border-border bg-card">
        {shown.map((event) => (
          <li className="flex items-baseline justify-between gap-3 px-4 py-3" key={event.id}>
            <span className="min-w-0">
              <span className="block font-medium text-[13.5px] leading-snug">
                {translate.has(`security.event.${event.event}`)
                  ? translate(`security.event.${event.event}`)
                  : event.event}
              </span>
              {event.ip && (
                <span className="mt-0.5 block text-[12px] text-subtle-foreground">{event.ip}</span>
              )}
            </span>
            <span className="shrink-0 text-[12.5px] text-subtle-foreground">
              <Timestamp value={event.occurredAt} />
            </span>
          </li>
        ))}
      </ul>
      {!all && events.length > RECENT_EVENTS && (
        <Button className="w-full" onClick={() => setAll(true)} size="lg" variant="outline">
          {translate("security.eventsAll", { count: events.length })}
        </Button>
      )}
    </div>
  );
}
