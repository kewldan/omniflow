"use client";

import { Avatar, AvatarFallback, AvatarImage } from "@omniflow/ui/avatar";
import { Badge } from "@omniflow/ui/badge";
import { Button } from "@omniflow/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@omniflow/ui/card";
import { Skeleton } from "@omniflow/ui/skeleton";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@omniflow/ui/table";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@omniflow/ui/tabs";
import { useSearchParams } from "next/navigation";
import { useFormatter, useLocale, useTranslations } from "next-intl";
import { type ReactNode, useEffect, useState } from "react";
import useSWR, { mutate as revalidate } from "swr";
import { AnnulChoice } from "@/components/admin/annul-choice";
import { rememberCustomer } from "@/components/admin/customer-picker";
import { useEnumLabel, useLanguageLabel } from "@/components/admin/enum-label";
import { ReasonDialog } from "@/components/admin/reason-dialog";
import { PageHeader } from "@/components/admin/resource-table";
import { StateNotice } from "@/components/admin/state-notice";
import { CopyButton } from "@/components/copy-button";
import { Timestamp } from "@/components/intl/timestamp";
import { type ApiError, fetcher } from "@/lib/api";
import {
  type BlocklistMatch,
  type CustomerProfile,
  formatBytes,
  formatMoney,
  type LedgerLine,
  type Listing,
  type OrderSummary,
  type SubscriptionDetail,
  useOperatorAction,
} from "@/lib/operations";
import { useSession } from "@/lib/session";
import { MessageCustomerCard, WalletAdjustmentCard } from "./customer-actions";
import { ActivityPanel, CustomerControlsPanel } from "./customer-controls";
import { AuditTimeline, ReferralPanel, SupportPanel } from "./customer-history";
import { LegacyRecords } from "./legacy-records";
import { LoyaltyPanel } from "./loyalty-panel";
import { MergePanel } from "./merge-panel";
import { NotificationsPanel } from "./notifications-panel";
import { ReferralAdminPanel } from "./referral-admin";
import { ReferralNetworkPanel } from "./referral-network";
import { SubscriptionActions, SubscriptionDevices } from "./subscription-actions";

/**
 * One customer, with every surface that touches them.
 *
 * The tabs are loaded lazily by SWR keying on the active tab, so opening a
 * profile does not fetch a wallet ledger nobody asked for — and a support
 * operator who cannot read finance never triggers the request at all.
 */
export function CustomerProfileView({ customerId }: { customerId: string }) {
  const translate = useTranslations("admin.customers");
  const language = useLanguageLabel();
  const locale = useLocale();
  const format = useFormatter();
  const { can } = useSession();
  // The merge picker offers the customers opened last, so the other half of
  // a duplicate is one click away.
  useEffect(() => {
    rememberCustomer(customerId);
  }, [customerId]);
  // The command palette opens a card straight on a tab (?tab=controls).
  const requestedTab = useSearchParams().get("tab");
  const [tab, setTab] = useState(requestedTab ?? "subscriptions");

  const base = `/v1/panel/customers/${customerId}`;
  const {
    data: profile,
    error,
    isLoading,
    mutate,
  } = useSWR<CustomerProfile, ApiError>(base, fetcher);

  if (error) {
    return (
      <StateNotice
        description={translate("notFoundDescription")}
        title={error.status === 404 ? translate("notFound") : translate("loadFailed")}
        variant={error.status === 404 ? "empty" : "danger"}
      />
    );
  }

  if (isLoading || !profile) {
    return (
      <div className="flex flex-col gap-4">
        <Skeleton className="h-10 w-72" />
        <Skeleton className="h-40 w-full" />
      </div>
    );
  }

  return (
    <div className="flex flex-col gap-5">
      <PageHeader
        actions={
          can("customers.write") ? (
            <StatusAction customerId={customerId} onDone={() => mutate()} status={profile.status} />
          ) : undefined
        }
        eyebrow={translate("title")}
        title={
          <span className="inline-flex items-center gap-3">
            <Avatar className="size-10">
              {profile.telegramId != null && (
                <AvatarImage
                  alt={translate("avatarAlt")}
                  src={`/v1/panel/customers/${encodeURIComponent(profile.id)}/avatar`}
                />
              )}
              <AvatarFallback className="font-mono text-xs">
                {profile.id.slice(0, 2).toUpperCase()}
              </AvatarFallback>
            </Avatar>
            <span className="font-mono text-xl">{profile.id}</span>
            <CopyButton label={translate("copyId")} value={profile.id} />
          </span>
        }
      />

      <Card>
        <CardHeader>
          <CardTitle>{translate("overview")}</CardTitle>
          <CardDescription>
            {translate("createdAt", {
              at: format.dateTime(new Date(profile.createdAt), "datetime"),
            })}
          </CardDescription>
        </CardHeader>
        <CardContent className="flex flex-wrap gap-x-8 gap-y-3">
          <Fact label={translate("columns.status")} value={translate(`status.${profile.status}`)} />
          <Fact label={translate("columns.telegram")} value={String(profile.telegramId ?? "—")} />
          <Fact label={translate("columns.locale")} value={language(profile.locale)} />
          <Fact
            label={translate("facts.subscriptions")}
            value={String(profile.activeSubscriptions)}
          />
          <Fact label={translate("facts.orders")} value={String(profile.orderCount)} />
          <Fact label={translate("facts.tickets")} value={String(profile.openTickets)} />
          <Fact label={translate("facts.referrals")} value={String(profile.referralCount)} />
          {profile.openFlags > 0 && (
            <span className="flex items-center gap-2">
              <Badge variant="warning">
                {translate("facts.flags", { count: profile.openFlags })}
              </Badge>
            </span>
          )}
          {profile.allowlisted && <Badge variant="neutral">{translate("facts.allowlisted")}</Badge>}
          {profile.dormantAt && (
            <Badge title={translate("facts.dormantHint")} variant="neutral">
              {translate("facts.dormant", {
                at: format.dateTime(new Date(profile.dormantAt), "date"),
              })}
            </Badge>
          )}
        </CardContent>
      </Card>

      <Tabs onValueChange={setTab} value={tab}>
        <TabsList>
          <TabsTrigger value="subscriptions">{translate("tabs.subscriptions")}</TabsTrigger>
          <TabsTrigger value="orders">{translate("tabs.orders")}</TabsTrigger>
          {can("finance.read") && (
            <TabsTrigger value="wallet">{translate("tabs.wallet")}</TabsTrigger>
          )}
          <TabsTrigger value="referrals">{translate("tabs.referrals")}</TabsTrigger>
          {can("support.read") && (
            <TabsTrigger value="support">{translate("tabs.support")}</TabsTrigger>
          )}
          <TabsTrigger value="notifications">{translate("tabs.notifications")}</TabsTrigger>
          <TabsTrigger value="controls">{translate("tabs.controls")}</TabsTrigger>
          <TabsTrigger value="activity">{translate("tabs.activity")}</TabsTrigger>
          {can("risk.read") && <TabsTrigger value="risk">{translate("tabs.risk")}</TabsTrigger>}
          {can("audit.read") && (
            <TabsTrigger value="timeline">{translate("tabs.timeline")}</TabsTrigger>
          )}
        </TabsList>

        <TabsContent value="subscriptions">
          <SubscriptionList active={tab === "subscriptions"} base={base} customerId={customerId} />
        </TabsContent>
        <TabsContent value="orders">
          <OrderList active={tab === "orders"} base={base} locale={locale} />
        </TabsContent>
        {can("finance.read") && (
          <TabsContent className="flex flex-col gap-4" value="wallet">
            {can("finance.write") && (
              <WalletAdjustmentCard
                customerId={customerId}
                onAdjusted={() => void revalidate(`${base}/wallet`)}
              />
            )}
            <WalletList active={tab === "wallet"} base={base} locale={locale} />
          </TabsContent>
        )}
        <TabsContent className="flex flex-col gap-4" value="referrals">
          <ReferralPanel active={tab === "referrals"} base={base} />
          {can("marketing.read") && (
            <ReferralNetworkPanel active={tab === "referrals"} customerId={customerId} />
          )}
          {can("marketing.write") && (
            <ReferralAdminPanel active={tab === "referrals"} customerId={customerId} />
          )}
          {can("marketing.read") && (
            <LoyaltyPanel
              active={tab === "referrals"}
              customerId={customerId}
              editable={can("marketing.write")}
            />
          )}
        </TabsContent>
        {can("support.read") && (
          <TabsContent className="flex flex-col gap-4" value="support">
            {can("support.write") && <MessageCustomerCard customerId={customerId} />}
            <SupportPanel active={tab === "support"} base={base} />
          </TabsContent>
        )}
        {/* Notification history needs only customers.read, because it is part of
            this customer's record: it says what was sent to them and, when
            nothing was, which decision held it back. */}
        <TabsContent value="notifications">
          <NotificationsPanel
            active={tab === "notifications"}
            base={base}
            customerId={customerId}
          />
        </TabsContent>
        <TabsContent value="controls">
          <CustomerControlsPanel customerId={customerId} />
        </TabsContent>
        <TabsContent value="activity">
          <div className="flex flex-col gap-4">
            <ActivityPanel active={tab === "activity"} customerId={customerId} />
            <LegacyRecords active={tab === "activity"} customerId={customerId} />
          </div>
        </TabsContent>
        {can("risk.read") && (
          <TabsContent value="risk">
            <RiskList active={tab === "risk"} base={base} />
          </TabsContent>
        )}
        {can("audit.read") && (
          <TabsContent value="timeline">
            <AuditTimeline active={tab === "timeline"} customerId={customerId} />
          </TabsContent>
        )}
      </Tabs>

      {/* Merging sits below the tabs rather than inside one, because it is not a
          view of this customer: it is the action that ends this record and moves
          everything on it somewhere else. */}
      <MergePanel customerId={customerId} />
    </div>
  );
}

function Fact({ label, value }: { label: string; value: string }) {
  return (
    <span className="flex flex-col">
      <span className="font-mono text-[10px] text-subtle-foreground uppercase tracking-[0.12em]">
        {label}
      </span>
      <span className="font-medium tabular-nums">{value}</span>
    </span>
  );
}

const SUSPEND_REASONS = ["fraud", "sharing", "abuse", "multiaccount", "customerAsked"] as const;
const REACTIVATE_REASONS = ["appeal", "mistake", "paymentConfirmed", "banServed"] as const;

/**
 * Suspend or reactivate, with a mandatory reason picked in a dialog.
 *
 * The API refuses a status change with no reason, so the button opens a dialog
 * that will not confirm without one rather than letting an operator discover the
 * requirement from an error. Suspension does not itself disable a Remnawave
 * user: the fulfillment pipeline observes customer state, and a panel click that
 * bypassed it would leave the two disagreeing.
 */
function StatusAction({
  customerId,
  onDone,
  status,
}: {
  customerId: string;
  onDone: () => void;
  status: string;
}) {
  const translate = useTranslations("admin.customers");
  const suspendReasons = useTranslations("admin.reasons.customerSuspend");
  const reactivateReasons = useTranslations("admin.reasons.customerReactivate");
  const { can } = useSession();
  const [asking, setAsking] = useState(false);
  const [annul, setAnnul] = useState(true);
  const { run, pending, error } = useOperatorAction();

  const next = status === "suspended" ? "active" : "suspended";
  const label = translate(`actions.${next === "suspended" ? "suspend" : "reactivate"}`);

  return (
    <>
      <Button
        disabled={pending}
        onClick={() => setAsking(true)}
        size="sm"
        variant={next === "suspended" ? "destructive" : "outline"}
      >
        {label}
      </Button>
      <ReasonDialog
        confirmLabel={label}
        description={translate(
          next === "suspended" ? "actions.suspendDescription" : "actions.reactivateDescription",
        )}
        destructive={next === "suspended"}
        error={error?.message}
        onConfirm={async (reason) => {
          const ok = await run(`/v1/panel/customers/${customerId}/status`, {
            body: {
              annulSubscriptions: next === "suspended" && annul && can("subscriptions.write"),
              status: next,
            },
            method: "POST",
            reason,
          });
          if (ok) {
            setAsking(false);
            onDone();
          }
        }}
        onOpenChange={setAsking}
        open={asking}
        pending={pending}
        presets={
          next === "suspended"
            ? SUSPEND_REASONS.map((key) => suspendReasons(key))
            : REACTIVATE_REASONS.map((key) => reactivateReasons(key))
        }
        title={translate(next === "suspended" ? "actions.suspendTitle" : "actions.reactivateTitle")}
      >
        {next === "suspended" && <AnnulChoice checked={annul} onChange={setAnnul} />}
      </ReasonDialog>
    </>
  );
}

function SubscriptionList({
  active,
  base,
  customerId,
}: {
  active: boolean;
  base: string;
  customerId: string;
}) {
  const translate = useTranslations("admin.customers");
  const label = useEnumLabel();
  const { data, isLoading } = useSWR<Listing<SubscriptionDetail>, ApiError>(
    active ? `${base}/subscriptions` : null,
    fetcher,
  );

  if (isLoading) {
    return <Skeleton className="h-32 w-full" />;
  }
  const items = data?.items ?? [];
  if (items.length === 0) {
    return <StateNotice title={translate("empty.subscriptions")} variant="empty" />;
  }

  return (
    <div className="grid gap-3 lg:grid-cols-2">
      {items.map((subscription) => (
        <Card className="p-4" key={subscription.id}>
          <div className="flex items-start justify-between gap-3">
            <div className="flex flex-col gap-0.5">
              <span className="font-medium">{subscription.label}</span>
              <span className="font-mono text-[11px] text-muted-foreground">
                {translate("subscription.slot", { slot: subscription.slot })}
                {subscription.remnawaveUsername ? ` · ${subscription.remnawaveUsername}` : ""}
              </span>
            </div>
            <Badge variant={subscription.status === "active" ? "success" : "neutral"}>
              {label("subscriptionStatus", subscription.status)}
            </Badge>
          </div>
          <dl className="mt-3 grid grid-cols-2 gap-2 text-sm">
            <Detail label={translate("subscription.plan")} value={subscription.planCode ?? "—"} />
            <Detail
              label={translate("subscription.entitlement")}
              value={subscription.entitlementStatus || "—"}
            />
            <Detail
              label={translate("subscription.endsAt")}
              value={<Timestamp mode="date" value={subscription.endsAt} />}
            />
            <Detail
              label={translate("subscription.traffic")}
              value={
                subscription.trafficAllowanceBytes
                  ? formatBytes(subscription.trafficAllowanceBytes)
                  : translate("subscription.unlimited")
              }
            />
          </dl>

          <SubscriptionDevices customerId={customerId} subscriptionId={subscription.id} />
          <SubscriptionActions
            current={{
              deviceLimit: subscription.deviceLimit,
              endsAt: subscription.endsAt,
              trafficAllowanceBytes: subscription.trafficAllowanceBytes,
            }}
            customerId={customerId}
            hasEntitlement={Boolean(subscription.entitlementId)}
            subscriptionId={subscription.id}
          />
        </Card>
      ))}
    </div>
  );
}

function Detail({ label, value }: { label: string; value: ReactNode }) {
  return (
    <div className="flex flex-col">
      <dt className="font-mono text-[10px] text-subtle-foreground uppercase tracking-[0.12em]">
        {label}
      </dt>
      <dd className="tabular-nums">{value}</dd>
    </div>
  );
}

function OrderList({ active, base, locale }: { active: boolean; base: string; locale: string }) {
  const translate = useTranslations("admin.customers");
  const label = useEnumLabel();
  const { data, isLoading } = useSWR<Listing<OrderSummary>, ApiError>(
    active ? `${base}/orders` : null,
    fetcher,
  );

  if (isLoading) {
    return <Skeleton className="h-32 w-full" />;
  }
  const items = data?.items ?? [];
  if (items.length === 0) {
    return <StateNotice title={translate("empty.orders")} variant="empty" />;
  }

  return (
    <Card className="overflow-x-auto">
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>{translate("order.createdAt")}</TableHead>
            <TableHead>{translate("order.operation")}</TableHead>
            <TableHead>{translate("order.state")}</TableHead>
            <TableHead>{translate("order.paid")}</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {items.map((order) => (
            <TableRow key={order.id}>
              <TableCell className="whitespace-nowrap font-mono text-[11px]" data-numeric>
                <Timestamp value={order.createdAt} />
              </TableCell>
              <TableCell>{label("orderOperation", order.operation)}</TableCell>
              <TableCell>
                <Badge variant="neutral">{label("orderState", order.state)}</Badge>
              </TableCell>
              <TableCell data-numeric>
                {formatMoney(order.paidMinor, order.currency, locale)}
              </TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
    </Card>
  );
}

function WalletList({ active, base, locale }: { active: boolean; base: string; locale: string }) {
  const translate = useTranslations("admin.customers");
  const label = useEnumLabel();
  const { data, isLoading } = useSWR<Listing<LedgerLine>, ApiError>(
    active ? `${base}/wallet` : null,
    fetcher,
  );

  if (isLoading) {
    return <Skeleton className="h-32 w-full" />;
  }
  const items = data?.items ?? [];
  if (items.length === 0) {
    return <StateNotice title={translate("empty.wallet")} variant="empty" />;
  }

  return (
    <Card className="overflow-x-auto">
      {/* The ledger is append-only: there is no edit control here by design. A
          correction is a compensating entry, made through the finance surface. */}
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>{translate("wallet.createdAt")}</TableHead>
            <TableHead>{translate("wallet.type")}</TableHead>
            <TableHead>{translate("wallet.reference")}</TableHead>
            <TableHead>{translate("wallet.amount")}</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {items.map((line) => (
            <TableRow key={line.id}>
              <TableCell className="whitespace-nowrap font-mono text-[11px]" data-numeric>
                <Timestamp value={line.createdAt} />
              </TableCell>
              <TableCell>{label("ledgerType", line.type)}</TableCell>
              <TableCell className="max-w-56 truncate font-mono text-[11px] text-muted-foreground">
                {line.referenceType}:{line.referenceId}
              </TableCell>
              <TableCell data-numeric>
                <span className={line.amountMinor < 0 ? "text-danger-foreground" : undefined}>
                  {formatMoney(line.amountMinor, line.currency, locale)}
                </span>
              </TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
    </Card>
  );
}

function RiskList({ active, base }: { active: boolean; base: string }) {
  const translate = useTranslations("admin.customers");
  const label = useEnumLabel();
  const { data, isLoading } = useSWR<Listing<BlocklistMatch>, ApiError>(
    active ? `${base}/risk` : null,
    fetcher,
  );

  if (isLoading) {
    return <Skeleton className="h-32 w-full" />;
  }
  const items = data?.items ?? [];
  if (items.length === 0) {
    return (
      <StateNotice
        description={translate("empty.riskDescription")}
        title={translate("empty.risk")}
        variant="empty"
      />
    );
  }

  return (
    <Card className="overflow-x-auto">
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>{translate("risk.detectedAt")}</TableHead>
            <TableHead>{translate("risk.source")}</TableHead>
            <TableHead>{translate("risk.subject")}</TableHead>
            <TableHead>{translate("risk.status")}</TableHead>
            <TableHead>{translate("risk.reason")}</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {items.map((match) => (
            <TableRow key={match.id}>
              <TableCell className="whitespace-nowrap font-mono text-[11px]" data-numeric>
                <Timestamp value={match.detectedAt} />
              </TableCell>
              <TableCell>{match.sourceName}</TableCell>
              <TableCell className="text-muted-foreground">
                {label("subjectKind", match.subjectKind)}
              </TableCell>
              <TableCell>
                <Badge variant={match.status === "blocked" ? "danger" : "neutral"}>
                  {label("matchStatus", match.status)}
                </Badge>
              </TableCell>
              <TableCell className="max-w-64 truncate text-muted-foreground">
                {match.decisionReason ?? "—"}
              </TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
    </Card>
  );
}
