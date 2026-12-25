"use client";

import { Badge } from "@omniflow/ui/badge";
import { Button } from "@omniflow/ui/button";
import { Card } from "@omniflow/ui/card";
import { Input } from "@omniflow/ui/input";
import { Label } from "@omniflow/ui/label";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@omniflow/ui/select";
import { Skeleton } from "@omniflow/ui/skeleton";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@omniflow/ui/table";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@omniflow/ui/tabs";
import { ArrowRight, Download, RotateCcw } from "lucide-react";
import Link from "next/link";
import { useLocale, useTranslations } from "next-intl";
import { useId, useState } from "react";
import useSWR from "swr";

import { CustomerChip } from "@/components/admin/customer-chip";
import { useEnumLabel } from "@/components/admin/enum-label";
import { PageHeader, ResourceTable } from "@/components/admin/resource-table";
import { StateNotice } from "@/components/admin/state-notice";
import { Timestamp } from "@/components/intl/timestamp";
import { type ApiError, fetcher, toQuery } from "@/lib/api";
import { useElapsed } from "@/lib/format";
import {
  formatMoney,
  type Listing,
  type OrderSummary,
  type Page,
  useOperatorAction,
} from "@/lib/operations";
import { PAYMENT_PROVIDERS } from "@/lib/payment-providers";
import { useSession } from "@/lib/session";
import { useLinkedTab } from "@/lib/use-linked-tab";
import { usePreferences } from "@/lib/use-preferences";
import { useUrlFilters } from "@/lib/use-url-filters";

const STATES = [
  "draft",
  "pending",
  "paid",
  "fulfilled",
  "cancelled",
  "expired",
  "partially_refunded",
  "refunded",
] as const;

const OPERATIONS = [
  "purchase",
  "upgrade",
  "downgrade",
  "extension",
  "topup",
  "addon",
  "gift",
  "goods",
  "renewal",
  "code",
  "traffic_reset",
  "traffic_change",
  "device_reduction",
  "squad_removal",
] as const;

type StuckPayment = {
  id: string;
  orderId: string;
  customerId: string;
  operation: string;
  provider: string;
  status: string;
  amountMinor: number;
  currency: string;
  updatedAt: string;
};

type DunningAttempt = {
  id: string;
  customerId: string;
  cycleKey: string;
  attempt: number;
  funding: string;
  outcome: string;
  failureCode?: string;
  scheduledFor: string;
  createdAt: string;
};

const TABS = ["orders", "stuck", "charges", "bedolaga"] as const;

/**
 * Finance: order search, the reconciliation queue, and the failed-charge review.
 *
 * The three are tabs of one page rather than three routes because they are the
 * same question at different stages — money expected, money stuck, money that
 * did not arrive — and an operator moves between them constantly.
 */
export function FinanceBrowser() {
  const translate = useTranslations("admin.finance");
  const [tab, setTab] = useLinkedTab(TABS, "orders");

  return (
    <div className="flex flex-col gap-5">
      <PageHeader description={translate("description")} title={translate("title")} />
      <Tabs onValueChange={setTab} value={tab}>
        <TabsList>
          <TabsTrigger value="orders">{translate("tabs.orders")}</TabsTrigger>
          <TabsTrigger value="stuck">{translate("tabs.stuck")}</TabsTrigger>
          <TabsTrigger value="charges">{translate("tabs.charges")}</TabsTrigger>
          <TabsTrigger value="bedolaga">{translate("tabs.bedolaga")}</TabsTrigger>
        </TabsList>
        <TabsContent value="orders">
          <OrderSearch />
        </TabsContent>
        <TabsContent value="stuck">
          <StuckPayments active={tab === "stuck"} />
        </TabsContent>
        <TabsContent value="charges">
          <FailedCharges active={tab === "charges"} />
        </TabsContent>
        <TabsContent value="bedolaga">
          <BedolagaPayments active={tab === "bedolaga"} />
        </TabsContent>
      </Tabs>
    </div>
  );
}

function OrderSearch() {
  const translate = useTranslations("admin.finance");
  const label = useEnumLabel();
  const locale = useLocale();
  const stateId = useId();
  const operationId = useId();
  const providerId = useId();
  const searchId = useId();

  const { filters, cursorStack, setFilter, reset, goNext, goPrevious, hasPrevious } = useUrlFilters(
    ["state", "operation", "provider", "q"],
  );
  const { preferences } = usePreferences();
  const pageSize = preferences.pageSize || 25;

  const query = toQuery({
    cursor: filters.cursor,
    operation: filters.operation,
    pageSize,
    provider: filters.provider,
    q: filters.q,
    state: filters.state,
  });

  const { data, error, isLoading, isValidating, mutate } = useSWR<
    Page<OrderSummary> & { stateCounts?: Record<string, number> },
    ApiError
  >(`/v1/panel/finance/orders${query}`, fetcher, { keepPreviousData: true });

  const filtersActive = Boolean(
    filters.state || filters.operation || filters.provider || filters.q,
  );
  const counts = data?.stateCounts ?? {};

  // How an order was paid: the wallet, a provider (with its method), or both.
  const paidWith = (order: OrderSummary): string => {
    const provider = order.paymentProvider
      ? [
          label("provider", order.paymentProvider),
          order.paymentMethod ? label("paymentMethod", order.paymentMethod) : "",
        ]
          .filter(Boolean)
          .join(" · ")
      : "";
    const wallet = order.walletMinor > 0 ? translate("method.wallet") : "";
    return [wallet, provider].filter(Boolean).join(" + ") || "—";
  };

  return (
    <div className="flex flex-col gap-4">
      <Card className="p-4">
        <div className="flex flex-wrap items-end gap-3">
          <div className="flex min-w-40 flex-col gap-1.5">
            <Label htmlFor={stateId}>{translate("filters.state")}</Label>
            <Select
              onValueChange={(value) => setFilter("state", value === "all" ? "" : value)}
              value={filters.state || "all"}
            >
              <SelectTrigger id={stateId}>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="all">{translate("filters.any")}</SelectItem>
                {STATES.map((state) => (
                  <SelectItem key={state} value={state}>
                    {label("orderState", state)}
                    {counts[state] !== undefined && ` (${counts[state]})`}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>

          <div className="flex min-w-40 flex-col gap-1.5">
            <Label htmlFor={operationId}>{translate("filters.operation")}</Label>
            <Select
              onValueChange={(value) => setFilter("operation", value === "all" ? "" : value)}
              value={filters.operation || "all"}
            >
              <SelectTrigger id={operationId}>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="all">{translate("filters.any")}</SelectItem>
                {OPERATIONS.map((operation) => (
                  <SelectItem key={operation} value={operation}>
                    {label("orderOperation", operation)}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>

          <div className="flex min-w-40 flex-col gap-1.5">
            <Label htmlFor={providerId}>{translate("filters.provider")}</Label>
            <Select
              onValueChange={(value) => setFilter("provider", value === "all" ? "" : value)}
              value={filters.provider || "all"}
            >
              <SelectTrigger id={providerId}>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="all">{translate("filters.any")}</SelectItem>
                {PAYMENT_PROVIDERS.map((provider) => (
                  <SelectItem key={provider} value={provider}>
                    {label("provider", provider)}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>

          <div className="flex min-w-56 flex-col gap-1.5">
            <Label htmlFor={searchId}>{translate("filters.search")}</Label>
            <Input
              defaultValue={filters.q}
              id={searchId}
              key={filters.q}
              onBlur={(event) => setFilter("q", event.target.value.trim())}
              onKeyDown={(event) => {
                if (event.key === "Enter") {
                  setFilter("q", event.currentTarget.value.trim());
                }
              }}
              placeholder={translate("filters.searchPlaceholder")}
            />
          </div>

          {filtersActive && (
            <Button onClick={reset} size="sm" variant="ghost">
              <RotateCcw />
              {translate("filters.clear")}
            </Button>
          )}

          <Button asChild className="ml-auto" size="sm" variant="outline">
            {/* A plain link: the response is a streamed CSV attachment, so the
                browser's own download handling is the correct one. */}
            <a href={`/v1/panel/finance/export${query}`}>
              <Download />
              {translate("export")}
            </a>
          </Button>
        </div>
      </Card>

      <ResourceTable<OrderSummary>
        columns={[
          translate("columns.createdAt"),
          translate("columns.customer"),
          translate("columns.operation"),
          translate("columns.method"),
          translate("columns.state"),
          translate("columns.paid"),
          translate("columns.refunded"),
          "",
        ]}
        error={error}
        filtersActive={filtersActive}
        loading={isLoading}
        onClearFilters={reset}
        onRetry={() => mutate()}
        pagination={{
          hasNext: Boolean(data?.nextCursor),
          hasPrevious,
          onNext: () => goNext(data?.nextCursor),
          onPrevious: goPrevious,
          page: cursorStack.length + 1,
        }}
        renderRow={(order) => (
          <TableRow key={order.id}>
            <TableCell className="whitespace-nowrap font-mono text-[11px]" data-numeric>
              <Link
                className="underline-offset-2 hover:underline"
                href={`/admin/finance/${order.id}`}
              >
                <Timestamp value={order.createdAt} />
              </Link>
            </TableCell>
            <TableCell>
              <CustomerChip id={order.customerId} />
            </TableCell>
            <TableCell>{label("orderOperation", order.operation)}</TableCell>
            <TableCell className="text-muted-foreground text-sm">{paidWith(order)}</TableCell>
            <TableCell>
              <Badge
                variant={
                  order.state === "fulfilled" || order.state === "paid" ? "success" : "neutral"
                }
              >
                {label("orderState", order.state)}
              </Badge>
            </TableCell>
            <TableCell data-numeric>
              {formatMoney(order.paidMinor, order.currency, locale)}
            </TableCell>
            <TableCell data-numeric>
              {order.refundedMinor > 0
                ? formatMoney(order.refundedMinor, order.currency, locale)
                : "—"}
            </TableCell>
            {/* The order detail was only ever reachable by pressing the
                timestamp, which is not where anybody looks for a way in. The
                arrow says the row opens; the timestamp link stays because it
                still works and removing it would break a habit for no gain. */}
            <TableCell className="w-10 text-right">
              <Button asChild size="icon-sm" variant="ghost">
                <Link aria-label={translate("openOrder")} href={`/admin/finance/${order.id}`}>
                  <ArrowRight aria-hidden />
                </Link>
              </Button>
            </TableCell>
          </TableRow>
        )}
        rows={data?.items ?? undefined}
        validating={isValidating}
      />
    </div>
  );
}

/**
 * The reconciliation queue.
 *
 * A payment that has been in flight for hours is a customer who has paid and is
 * waiting. Reconciling re-polls the provider through the existing idempotent
 * payment service; the panel never decides how a payment settles.
 */
function StuckPayments({ active }: { active: boolean }) {
  const translate = useTranslations("admin.finance");
  const label = useEnumLabel();
  const locale = useLocale();
  const { can } = useSession();
  const { data, isLoading, mutate } = useSWR<
    Listing<StuckPayment & { ageSeconds?: number }>,
    ApiError
  >(active ? "/v1/panel/finance/stuck-payments" : null, fetcher);

  if (isLoading) {
    return <Skeleton className="h-32 w-full" />;
  }
  const items = data?.items ?? [];
  if (items.length === 0) {
    return (
      <StateNotice
        description={translate("empty.stuckDescription")}
        title={translate("empty.stuck")}
        variant="empty"
      />
    );
  }

  return (
    <Card className="overflow-x-auto">
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>{translate("columns.updatedAt")}</TableHead>
            <TableHead>{translate("columns.provider")}</TableHead>
            <TableHead>{translate("columns.state")}</TableHead>
            <TableHead>{translate("columns.amount")}</TableHead>
            <TableHead>{translate("columns.customer")}</TableHead>
            <TableHead />
          </TableRow>
        </TableHeader>
        <TableBody>
          {items.map((payment) => (
            <TableRow key={payment.id}>
              <TableCell className="whitespace-nowrap font-mono text-[11px]" data-numeric>
                <Timestamp value={payment.updatedAt} />
              </TableCell>
              <TableCell>{label("provider", payment.provider)}</TableCell>
              <TableCell>
                <Badge variant="warning">{label("intentStatus", payment.status)}</Badge>
              </TableCell>
              <TableCell data-numeric>
                {formatMoney(payment.amountMinor, payment.currency, locale)}
              </TableCell>
              <TableCell>
                <CustomerChip id={payment.customerId} />
              </TableCell>
              <TableCell>
                {can("finance.write") && (
                  <ReconcilePayment intentId={payment.id} onDone={() => mutate()} />
                )}
              </TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
    </Card>
  );
}

/**
 * Asks the provider what actually happened to one payment.
 *
 * This is the safe half of a retry. It never charges anything and never
 * rewrites a status by hand: it re-polls the provider and lets the ordinary
 * settlement path record the answer, so a payment that quietly succeeded is
 * reconciled and one that quietly failed stops looking stuck. A panel that
 * could set a payment to "succeeded" directly would be a way to grant an
 * entitlement nobody paid for.
 */
function ReconcilePayment({ intentId, onDone }: { intentId: string; onDone: () => void }) {
  const translate = useTranslations("admin.finance");
  const { run, pending } = useOperatorAction();
  return (
    <Button
      disabled={pending}
      onClick={async () => {
        const ok = await run(`/v1/panel/finance/payments/${intentId}/reconcile`, {
          body: { outcome: "requested" },
          method: "POST",
        });
        if (ok) {
          onDone();
        }
      }}
      size="sm"
      variant="outline"
    >
      {translate("detail.reconcile")}
    </Button>
  );
}

type BedolagaPayment = {
  id: string;
  provider: string;
  providerReference: string;
  bedolagaUserId?: number;
  customerId?: string;
  amountMinor: number;
  currency: string;
  paymentType?: string;
  status: "credited" | "needs_review" | "resolved";
  reason?: string;
  createdAt: string;
  resolutionNote?: string;
};

/**
 * Payments the previous bot opened that settled after the migration.
 *
 * A customer who started a top-up in Bedolaga and paid after the cutover is
 * credited automatically to the customer the payment named. The ones that
 * could not be attributed wait here, oldest decision first, until an operator
 * deals with them — credits the right customer from their card, or refunds the
 * payment in the provider's dashboard — and resolves them with a note.
 */
function BedolagaPayments({ active }: { active: boolean }) {
  const translate = useTranslations("admin.finance");
  const label = useEnumLabel();
  const locale = useLocale();
  const { can } = useSession();
  const { data, isLoading, mutate } = useSWR<Listing<BedolagaPayment>, ApiError>(
    active ? "/v1/panel/finance/bedolaga-payments" : null,
    fetcher,
  );

  if (isLoading) {
    return <Skeleton className="h-32 w-full" />;
  }
  const items = data?.items ?? [];
  if (items.length === 0) {
    return (
      <StateNotice
        description={translate("empty.bedolagaDescription")}
        title={translate("empty.bedolaga")}
        variant="empty"
      />
    );
  }

  return (
    <Card className="overflow-x-auto">
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>{translate("columns.createdAt")}</TableHead>
            <TableHead>{translate("columns.provider")}</TableHead>
            <TableHead>{translate("columns.amount")}</TableHead>
            <TableHead>{translate("columns.state")}</TableHead>
            <TableHead>{translate("columns.customer")}</TableHead>
            <TableHead />
          </TableRow>
        </TableHeader>
        <TableBody>
          {items.map((claim) => (
            <TableRow key={claim.id}>
              <TableCell className="whitespace-nowrap font-mono text-[11px]" data-numeric>
                <Timestamp value={claim.createdAt} />
              </TableCell>
              <TableCell>
                {label("provider", claim.provider)}
                <div className="font-mono text-[11px] text-muted-foreground">
                  {claim.providerReference}
                </div>
              </TableCell>
              <TableCell data-numeric>
                {formatMoney(claim.amountMinor, claim.currency, locale)}
              </TableCell>
              <TableCell>
                <Badge
                  variant={
                    claim.status === "needs_review"
                      ? "warning"
                      : claim.status === "credited"
                        ? "success"
                        : "neutral"
                  }
                >
                  {translate(`bedolaga.status.${claim.status}`)}
                </Badge>
                {claim.reason && (
                  <div className="text-muted-foreground text-xs">
                    {translate(`bedolaga.reason.${claim.reason}`)}
                  </div>
                )}
                {claim.resolutionNote && (
                  <div className="text-muted-foreground text-xs">{claim.resolutionNote}</div>
                )}
              </TableCell>
              <TableCell className="font-mono text-[11px]">
                {claim.customerId ? (
                  <CustomerChip id={claim.customerId} />
                ) : claim.bedolagaUserId ? (
                  `Bedolaga #${claim.bedolagaUserId}`
                ) : (
                  "—"
                )}
              </TableCell>
              <TableCell>
                {claim.status === "needs_review" && can("finance.write") && (
                  <ResolveBedolagaPayment claimId={claim.id} onDone={() => mutate()} />
                )}
              </TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
    </Card>
  );
}

function ResolveBedolagaPayment({ claimId, onDone }: { claimId: string; onDone: () => void }) {
  const translate = useTranslations("admin.finance");
  const { run, pending } = useOperatorAction();
  const [note, setNote] = useState("");
  return (
    <form
      className="flex items-center gap-2"
      onSubmit={async (event) => {
        event.preventDefault();
        const ok = await run(`/v1/panel/finance/bedolaga-payments/${claimId}/resolve`, {
          body: { note: note.trim() },
          method: "POST",
        });
        if (ok) {
          setNote("");
          onDone();
        }
      }}
    >
      <Input
        aria-label={translate("bedolaga.note")}
        className="h-8 w-56"
        maxLength={500}
        onChange={(event) => setNote(event.target.value)}
        placeholder={translate("bedolaga.note")}
        value={note}
      />
      <Button disabled={pending || !note.trim()} size="sm" type="submit" variant="outline">
        {translate("bedolaga.resolve")}
      </Button>
    </form>
  );
}

/**
 * Failed automatic charges.
 *
 * This is a review surface, not a control surface. A failed charge retries on
 * its own bounded schedule and then hands the customer back to manual renewal;
 * nothing here re-triggers one, because the customer has already been told to
 * renew and charging them again from a panel click would be a second attempt
 * they did not ask for.
 */
function FailedCharges({ active }: { active: boolean }) {
  const translate = useTranslations("admin.finance");
  const duration = useElapsed();
  const { data, isLoading } = useSWR<Page<DunningAttempt>, ApiError>(
    active ? "/v1/panel/finance/failed-charges" : null,
    fetcher,
  );

  if (isLoading) {
    return <Skeleton className="h-32 w-full" />;
  }
  const items = data?.items ?? [];
  if (items.length === 0) {
    return (
      <StateNotice
        description={translate("empty.chargesDescription")}
        title={translate("empty.charges")}
        variant="empty"
      />
    );
  }

  return (
    <Card className="overflow-x-auto">
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>{translate("columns.createdAt")}</TableHead>
            <TableHead>{translate("columns.customer")}</TableHead>
            <TableHead>{translate("columns.attempt")}</TableHead>
            <TableHead>{translate("columns.funding")}</TableHead>
            <TableHead>{translate("columns.outcome")}</TableHead>
            <TableHead>{translate("columns.failureCode")}</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {items.map((attempt) => (
            <TableRow key={attempt.id}>
              <TableCell className="whitespace-nowrap font-mono text-[11px]" data-numeric>
                <Timestamp value={attempt.createdAt} />
              </TableCell>
              <TableCell>
                <CustomerChip id={attempt.customerId} />
              </TableCell>
              <TableCell data-numeric>{attempt.attempt}</TableCell>
              <TableCell>{translate(`funding.${attempt.funding}`)}</TableCell>
              <TableCell>
                <Badge variant={attempt.outcome === "abandoned" ? "danger" : "warning"}>
                  {translate(`outcome.${attempt.outcome}`)}
                </Badge>
              </TableCell>
              <TableCell className="font-mono text-[11px] text-muted-foreground">
                {attempt.failureCode ?? "—"}
              </TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
      <p className="border-border border-t p-3 text-muted-foreground text-xs">
        {translate("chargesNote", { window: duration(60 * 60 * 40) })}
      </p>
    </Card>
  );
}
