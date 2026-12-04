"use client";

import { useTranslations } from "next-intl";
import { useCallback, useState } from "react";

import { ApiError, apiFetch } from "./api";
import type { Submission } from "./idempotency";
import { operatorReasonHeaders } from "./operator-reason";

// The one money and byte formatters, shared with the customer panel.
export { formatBytes } from "./format";
export { formatMoney } from "./money";
export { operatorReasonHeaders };

/**
 * Shapes returned by the /v1/panel operations endpoints.
 *
 * They mirror the Go structs in `internal/panelpg`, which are the same values
 * `api/openapi.yaml` describes. They are declared here rather than imported
 * from the generated client for the reason recorded in `lib/api.ts`: the panel
 * uses the shared typed transport, not the generated SWR hooks, because those
 * carry neither the session cookie nor the CSRF token.
 */

export type Metric = {
  key: string;
  definition: string;
  value: number;
  /** The same measure over the preceding window; absent for a point-in-time total. */
  comparison?: number;
  /** The measure in 24-hour buckets; absent for a point-in-time total. */
  series?: SeriesPoint[];
  /** "history" ends now, oldest first; "upcoming" starts now, soonest first. */
  seriesKind?: "history" | "upcoming";
};

export type SeriesPoint = {
  start: string;
  value: number;
};

export type DependencyCheck = {
  name: string;
  healthy: boolean;
  error?: string;
  checkedAt: string;
  latencyMs: number;
  consecutiveFailures?: number;
};

export type ProviderHealth = {
  provider: string;
  merchantId?: string;
  enabled: boolean;
  connectionStatus: string;
  webhookStatus: string;
  connectionCheckedAt?: string;
  webhookLastEventAt?: string;
};

export type HealthReport = {
  healthy: boolean;
  dependencies: DependencyCheck[] | null;
  paymentProviders: ProviderHealth[] | null;
  goodsProviders: { slug: string; status: string; enabled: boolean; lowBalance: boolean }[] | null;
};

export type MaintenanceState = {
  active: boolean;
  source: string;
  reason: string;
  noticeRu: string;
  noticeEn: string;
  expectedReturnAt?: string;
  activatedAt?: string;
  updatedAt: string;
};

export type Incident = {
  id: string;
  action: string;
  source: string;
  reason: string;
  actorType: string;
  occurredAt: string;
};

export type RevenueLine = {
  currency: string;
  paidMinor: number;
  walletMinor: number;
  refundedMinor: number;
  orderCount: number;
  previousPaidMinor?: number;
  /** Provider money in 24-hour buckets, oldest first. */
  paidSeries?: SeriesPoint[];
};

export type AttentionItem = {
  key: string;
  severity: "alert" | "warning";
  count: number;
  href: string;
};

export type Dashboard = {
  windowSeconds: number;
  generatedAt: string;
  timezone: string;
  customers: Metric[];
  subscriptions: Metric[];
  payments: Metric[];
  revenue: RevenueLine[] | null;
  support: Metric[];
  operations: Metric[];
  attention: AttentionItem[] | null;
  /** What customers hold on their wallets now; absent without finance.read. */
  walletBalances?: WalletBalance[] | null;
};

export type WalletBalance = {
  currency: string;
  totalMinor: number;
  holders: number;
};

export type CustomerSummary = {
  id: string;
  status: string;
  locale: string;
  timezone: string;
  createdAt: string;
  telegramId?: number;
  suspendedAt?: string;
  deletedAt?: string;
};

export type CustomerProfile = CustomerSummary & {
  activeSubscriptions: number;
  orderCount: number;
  openTickets: number;
  referralCount: number;
  openFlags: number;
  allowlisted: boolean;
  dormantAt?: string;
};

export type SubscriptionDetail = {
  id: string;
  slot: number;
  label: string;
  status: string;
  remnawaveUserId?: number;
  remnawaveUsername?: string;
  entitlementId?: string;
  entitlementStatus?: string;
  startsAt?: string;
  endsAt?: string;
  trafficAllowanceBytes?: number;
  deviceLimit?: number;
  planCode?: string;
  planVersion?: number;
};

export type OrderSummary = {
  id: string;
  state: string;
  operation: string;
  currency: string;
  subtotalMinor: number;
  discountMinor: number;
  walletMinor: number;
  externalMinor: number;
  paidMinor: number;
  refundedMinor: number;
  customerId: string;
  subscriptionId?: string;
  createdAt: string;
  updatedAt: string;
  /** How an external payment was made; absent for wallet-only or unpaid orders. */
  paymentProvider?: string;
  paymentMethod?: string;
};

export type LedgerLine = {
  id: string;
  transactionId: string;
  type: string;
  referenceType: string;
  referenceId: string;
  reason?: string;
  currency: string;
  amountMinor: number;
  createdAt: string;
};

export type PlanSummary = {
  id: string;
  code: string;
  kind: string;
  visible: boolean;
  highlighted?: boolean;
  sortOrder: number;
  maxConcurrentPerCustomer?: number;
  latestVersion: number;
  orderLineCount: number;
  archivedAt?: string;
  /** The Remnawave user tag subscriptions on the plan carry. */
  remnawaveTag?: string;
};

export type Promotion = {
  id: string;
  code: string;
  kind: string;
  value: number;
  currency?: string;
  active: boolean;
  stackable: boolean;
  precedence: number;
  perCustomerLimit: number;
  redemptionLimit?: number;
  redemptionCount: number;
  discountMinor: number;
  startsAt?: string;
  endsAt?: string;
  /**
   * Who may redeem it; `discountCooldownDays` is "a discount at most once in N
   * days", `minimumPeriodDays` is "only when paying for at least N days".
   */
  eligibility?: Record<string, unknown>;
};

/**
 * A promotion pointed at one customer.
 *
 * The discount itself lives on the promotion, so the stacking rules,
 * precedence, and rejection reasons that already govern promotions govern this
 * too. What the offer adds is a target, a validity window, its own copy in both
 * languages, and single-use redemption.
 */
/**
 * One immutable version of a plan.
 *
 * A version is never edited: once an order references it, changing it would
 * re-price history. The editor publishes the next version instead.
 */
export type PlanVersion = {
  id: string;
  version: number;
  billingPeriod: string;
  durationSeconds: number;
  trafficAllowanceBytes?: number;
  deviceLimit?: number;
  squadIds: string[];
  squadSelection: string;
  minSelectableSquads: number;
  maxSelectableSquads?: number;
  upgradePolicy: string;
  downgradePolicy: string;
  cancellationPolicy: string;
  gracePeriodSeconds: number;
  trialEligibility: string;
  recurringCapable: boolean;
  prices: Record<string, number>;
  createdAt: string;
  retiredAt?: string;
  /** The squads a customer may choose, with the label each language shows. */
  offeredSquads?: { squadId: string; labelRu: string; labelEn: string }[];
  /** The add-ons sold with this version; publishing replaces the set. */
  addonIds?: string[];
  /** Remnawave's trafficLimitStrategy for users on this version. */
  trafficResetStrategy?: string;
  /** The Remnawave external squad that shapes the subscription page. */
  externalSquadId?: string;
  /** The most traffic add-ons may add to one subscription. */
  maxAddonTrafficBytes?: number;
  /** A paid traffic reset's price as a share of the version's, in basis points. */
  trafficResetPriceBps?: number;
  periods?: {
    days: number;
    currency: string;
    amountMinor: number;
    forPurchase: boolean;
    forRenewal: boolean;
    /** The period the bot and the checkout recommend; at most one per currency. */
    highlighted?: boolean;
  }[];
  customDaysMin?: number;
  customDaysMax?: number;
  dayPrices?: Record<string, number>;
  /** A traffic volume the customer chooses, priced per gigabyte by currency. */
  customTrafficMinGb?: number;
  customTrafficMaxGb?: number;
  gbPrices?: Record<string, number>;
  /** `fixed`, `fixed_with_topup`, or `selectable`; see the traffic editor. */
  trafficMode?: string;
  trafficPackages?: { gb: number; currency: string; amountMinor: number }[];
  /** Billed one day at a time from the wallet, pausable by the customer. */
  dailyBilling?: boolean;
};

export type PersonalOffer = {
  id: string;
  customerId: string;
  promotionId: string;
  planId?: string;
  titleRu: string;
  titleEn: string;
  termsRu?: string;
  termsEn?: string;
  status: string;
  startsAt: string;
  expiresAt: string;
  orderId?: string;
  createdAt: string;
  resolvedAt?: string;
};

export type FulfillmentOperation = {
  id: string;
  entitlementId: string;
  customerId: string;
  operation: string;
  status: string;
  attemptCount: number;
  nextAttemptAt: string;
  lastErrorCode?: string;
  correlationId: string;
  createdAt: string;
};

export type WebhookEvent = {
  id: string;
  provider: string;
  providerEventId: string;
  signatureValid: boolean;
  status: string;
  errorCode?: string;
  receivedAt: string;
  processedAt?: string;
};

export type BlocklistMatch = {
  id: string;
  customerId: string;
  sourceSlug: string;
  sourceName: string;
  subjectKind: string;
  status: string;
  decisionReason?: string;
  detectedAt: string;
  decidedAt?: string;
};

export type AnomalySignal = {
  id: string;
  metric: string;
  severity: "warning" | "alert";
  subjectType: string;
  subjectId: string;
  observed: number;
  threshold: number;
  sampleSize: number;
  windowStart: string;
  windowEnd: string;
  evidence: Record<string, unknown>;
  status: string;
  detectedAt: string;
};

export type AnomalyRule = {
  metric: string;
  enabled: boolean;
  windowSeconds: number;
  warnThreshold: number;
  alertThreshold: number;
  minimumSample: number;
};

export type Gift = {
  id: string;
  orderId: string;
  senderId: string;
  recipientId?: string;
  kind: string;
  currency: string;
  creditMinor?: number;
  codeHint: string;
  status: string;
  claimAttempts: number;
  expiresAt: string;
  claimedAt?: string;
  createdAt: string;
};

export type GoodsProduct = {
  id: string;
  code: string;
  providerSlug: string;
  kind: string;
  durationMonths?: number;
  starQuantity?: number;
  /** A custom-amount Stars product: the customer picks between these. */
  minStarQuantity?: number;
  maxStarQuantity?: number;
  starPresets?: number[];
  visible: boolean;
  sortOrder: number;
  archivedAt?: string;
  localizations?: Record<string, { name: string; description: string }>;
  pricing?: {
    currency: string;
    markupBps: number;
    rounding: string;
    fixedAmountMinor?: number;
    /** A fixed price per Star. */
    unitPriceMinor?: number;
    quoteTtlSeconds: number;
  };
};

export type GoodsOrder = {
  orderId: string;
  customerId: string;
  productId: string;
  quantity: number;
  recipient: string;
  recipientIsSelf: boolean;
  quotedCostMinor: number;
  quotedPriceMinor: number;
  /** Absent when the cost is unknown. */
  marginMinor?: number;
  currency: string;
  status: string;
  deliveryStatus?: string;
  deliveryAttempts?: number;
  failureClass?: string;
  errorCode?: string;
  refunded: boolean;
  createdAt: string;
  productKind: string;
  productCode: string;
  starQuantity?: number;
  source: string;
  paidMinor: number;
  provider?: string;
  providerRequestId?: string;
  broadcastingAt?: string;
  txHash?: string;
  costNano?: number;
  settledCostMinor?: number;
  rateMinor?: number;
  rateSource?: string;
  providerConfirmed?: boolean;
  dryRun: boolean;
};

export type ProviderSettings = {
  provider: string;
  merchantId: string;
  enabled: boolean;
  displayOrder: number;
  credentialsSet: boolean;
  webhookSecretSet: boolean;
  adapterRecurring: boolean;
  recurringEnabled: boolean;
  recurringTestStatus: string;
  connectionStatus: string;
  connectionErrorCode?: string;
  webhookStatus: string;
  webhookLastEventAt?: string;
};

export type CommerceSettings = {
  topUp: {
    enabled: boolean;
    currency: string;
    presetsMinor: number[] | null;
    minimumMinor: number;
    maximumMinor: number;
    windowSeconds: number;
    windowLimitMinor: number;
  };
  subscriptions: { multiEnabled: boolean; maxPerCustomer: number };
  paymentGuidance?: {
    manualInstructionsRu: string;
    manualInstructionsEn: string;
    supportTopUp: boolean;
  };
  updatedAt: string;
};

/**
 * One contrast problem in the operator's palette.
 *
 * The ratio is computed by the API rather than in the browser, and there is
 * deliberately no second implementation of the WCAG formula here: two of them
 * would eventually disagree about which palettes are allowed, and only the one
 * that refuses saves would be right.
 */
export type BrandingWarning = {
  code: "pair_unreadable" | "pair_below_aa";
  mode: "light" | "dark";
  foreground: string;
  background: string;
  ratio: number;
  blocking: boolean;
};

export type Palette = Record<string, string>;

export type ThemeSettings = {
  theme: {
    light?: Palette;
    dark?: Palette;
    radius: string;
    density: string;
    allowedThemes: string[];
    defaultTheme: string;
  };
  css: string;
  warnings: BrandingWarning[];
  /** The tokens this build honours, so the screen never offers one it cannot set. */
  themable: string[];
  version: number;
  updatedAt: string;
  updatedBy?: string;
};

export type BrandingAsset = {
  kind: string;
  contentType: string;
  byteSize: number;
  checksum: string;
  updatedAt: string;
  updatedBy?: string;
};

export type BrandingAssets = {
  items: BrandingAsset[] | null;
  kinds: string[];
  contentTypes: string[];
  maxBytes: number;
};

/**
 * The connection guidance an installation gives its customers.
 *
 * The same rows are read by the Telegram bot and by the customer web panel, so
 * a change here changes both — which is the property this catalogue exists to
 * keep. The labels are stored per locale rather than resolved from a message
 * catalogue, because an operator who adds a platform has no way to add a key to
 * a compiled one.
 */
export type ConnectPlatform = {
  slug: string;
  labelEn: string;
  labelRu: string;
  enabled: boolean;
  sortOrder: number;
  updatedAt: string;
  updatedBy?: string;
};

export type ConnectClient = {
  id?: string;
  platform: string;
  name: string;
  /** Concatenated with the subscription link. Validated by the API, not here. */
  scheme: string;
  downloadUrl?: string;
  instructionsEn?: string;
  instructionsRu?: string;
  enabled: boolean;
  sortOrder: number;
  updatedAt: string;
  updatedBy?: string;
};

/**
 * A store link, or a GitHub release asset the worker mirrors into the object
 * store and the API serves from this installation's own address.
 */
export type ConnectDownload = {
  id?: string;
  clientId: string;
  kind: "store" | "mirror";
  label: string;
  url?: string;
  sourceRepo?: string;
  tagPrefix?: string;
  assetPattern?: string;
  enabled: boolean;
  sortOrder: number;
  /** What the mirror holds now; written by the worker. */
  version?: string;
  fileName?: string;
  sizeBytes?: number;
  checksum?: string;
  fetchedAt?: string;
  checkedAt?: string;
  nextCheckAt?: string;
  lastError?: string;
  path?: string;
  updatedAt: string;
  updatedBy?: string;
};

export type ConnectCatalogue = {
  platforms: ConnectPlatform[];
  clients: ConnectClient[];
  downloads: ConnectDownload[];
  /** Whether an object store is configured to keep mirrored installers. */
  mirroring: boolean;
  maxFileBytes: number;
};

/**
 * Sales over a period the operator chose.
 *
 * Provider money and wallet credit are separate fields on purpose and must not
 * be added: the balance was already counted as revenue when it was funded.
 * Refunds are keyed on the date they were issued rather than on the sale they
 * reverse, so re-running a report over a closed period returns the same figures.
 */
export type SalesLine = {
  operation: string;
  currency: string;
  orders: number;
  subtotalMinor: number;
  discountMinor: number;
  paidMinor: number;
  walletMinor: number;
};

export type PlanSales = {
  planCode: string;
  planVersion: number;
  billingPeriod: string;
  currency: string;
  orders: number;
  grossMinor: number;
};

export type DaySales = {
  /** `YYYY-MM-DD` in the timezone the report was asked for. */
  day: string;
  currency: string;
  orders: number;
  paidMinor: number;
  walletMinor: number;
};

export type PeriodRefunds = {
  currency: string;
  refunds: number;
  refundedMinor: number;
};

export type SalesReport = {
  since: string;
  until: string;
  timezone: string;
  currency?: string;
  byOperation: SalesLine[];
  byPlan: PlanSales[];
  byDay: DaySales[];
  refunds: PeriodRefunds[];
  /**
   * A cohort figure: the denominator is trials claimed in the period, the
   * numerator counts conversions at any later time. A period ending today reads
   * low by construction, which the screen says rather than hides.
   */
  trials: { trials: number; converted: number; cohort: boolean };
  /**
   * Of the customers who paid in the period, how many had paid before it,
   * counting payments the previous bot took before a migration.
   */
  payers: { payers: number; returning: number };
  /** What the previous bot took in the period; never part of the sales above. */
  legacy: { currency: string; payments: number; amountMinor: number }[];
  /** What the previous bot's shop delivered in the period; history, never sales. */
  legacyGoods?: { currency: string; orders: number; quantity: number; amountMinor: number }[];
  generatedAt: string;
};

/**
 * Payment health per provider.
 *
 * Two rates, and the difference between them is the point. `settlementRate` is
 * settled ÷ (settled + failed): how often the adapter completes a payment it was
 * asked to take. `completionRate` adds the customers who walked away, which is
 * the funnel rather than the acquirer. Both are absent rather than zero when
 * nothing reached a decision, because "nobody paid" and "everybody failed" are
 * opposite facts.
 */
export type ProviderHealthLine = {
  provider: string;
  currency: string;
  intents: number;
  settled: number;
  failed: number;
  abandoned: number;
  /** In neither rate's denominator: an intent created minutes ago has not failed. */
  stillOpen: number;
  settledMinor: number;
  medianSettleSeconds: number;
  p95SettleSeconds: number;
  oldestOpenSeconds: number;
  settlementRate?: number;
  completionRate?: number;
};

export type ProviderHealthDay = {
  day: string;
  provider: string;
  intents: number;
  settled: number;
  failed: number;
};

export type WebhookHealthLine = {
  provider: string;
  received: number;
  rejected: number;
  failed: number;
  processed: number;
};

export type PaymentHealthReport = {
  since: string;
  until: string;
  timezone: string;
  providers: ProviderHealthLine[];
  byDay: ProviderHealthDay[];
  webhooks: WebhookHealthLine[];
  generatedAt: string;
};

/**
 * Traffic, read live from Remnawave on every request.
 *
 * Omniflow stores none of this. Remnawave owns traffic, nodes, and connections;
 * the report adds the one thing Omniflow can — which customer holds a given
 * Remnawave user — and keeps no history, because keeping one would be the first
 * step towards Omniflow having an opinion about traffic.
 */
export type NodeLine = {
  name: string;
  countryCode?: string;
  connected: boolean;
  disabled: boolean;
  usedBytes: number;
  limitBytes: number;
  /** Absent when the node has no limit: it cannot be "filling up". */
  usedShare?: number;
  usersOnline?: number;
};

export type ConsumerLine = {
  remnawaveId: number;
  username: string;
  usedBytes: number;
  lifetimeBytes: number;
  limitBytes: number;
  /** Empty for a Remnawave user Omniflow did not create. */
  customerId?: string;
  label?: string;
  status?: string;
};

export type TrafficReport = {
  nodes: NodeLine[];
  /** False when the panel did not answer. An empty list means neither thing. */
  nodesReported: boolean;
  nodesDetail?: string;
  consumers: ConsumerLine[];
  /** How much of the user base the ranking covers, and how much there is. */
  scanned: number;
  total: number;
};

/**
 * An information page: the FAQ, the terms, the offer, the privacy policy.
 *
 * `slug` is the identity rather than a field beside a generated one, because the
 * address is the thing that has to be stable — a payment provider approved a
 * URL. The body is the operator's source text; the public surfaces receive it
 * parsed into blocks and never as HTML.
 */
export type InfoPageLocale = {
  locale: string;
  title: string;
  body: string;
};

export type InfoPage = {
  slug: string;
  kind: string;
  /** Absent for a draft, which answers 404 publicly. */
  publishedAt?: string;
  /** A published page can be unlisted: a stable address without a menu entry. */
  listed: boolean;
  sortOrder: number;
  locales?: InfoPageLocale[];
  availableLocales?: string[];
  updatedAt: string;
  updatedBy?: string;
};

export type InfoPageList = {
  items: InfoPage[] | null;
  kinds: string[];
};

/**
 * A wholesale code batch.
 *
 * The plaintext codes appear in exactly one place — the response to creating a
 * batch — and nowhere else, because only their SHA-256 is stored. `GeneratedBatch`
 * is a separate type from `CodeBatch` for that reason: there is no field on the
 * stored shape to put a code in, so no listing screen can render one by accident.
 */
export type CodeBatch = {
  id: string;
  reference: string;
  planCode: string;
  planVersionId?: string;
  planVersion: number;
  billingPeriod: string;
  quantity: number;
  unitPriceMinor: number;
  currency: string;
  note?: string;
  /** Codes nobody has redeemed yet, and therefore what revoking would kill. */
  issued: number;
  redeemed: number;
  revoked: number;
  expiresAt?: string;
  revokedAt?: string;
  revokeReason?: string;
  createdAt: string;
  createdBy?: string;
};

export type GeneratedBatch = {
  batch: CodeBatch;
  /** Returned once. There is no way to ask for them again. */
  codes: string[];
};

export type CodeBatchList = {
  items: CodeBatch[] | null;
  maxBatchSize: number;
};

/**
 * Merging one customer account into another.
 *
 * The preview is the substance: a merge cannot be undone, so everything that
 * would move is counted and every reason it cannot happen is listed before
 * anything does. The API recomputes the blockers when the merge is applied, so a
 * preview that went stale between the screen and the button cannot let a refused
 * merge through.
 */
export type MergeBalance = { currency: string; balanceMinor: number };

export type MergeSide = {
  id: string;
  status: string;
  createdAt: string;
  activeSubscriptions: number;
  orders: number;
  tickets: number;
  identities: number;
  referralsMade: number;
  trialClaims: number;
  wallet: MergeBalance[];
  /** Set when this account has already been absorbed by another. */
  mergedInto?: string;
};

export type MergePreview = {
  source: MergeSide;
  target: MergeSide;
  /** Empty when the merge can proceed. */
  blockers: string[];
  /** Consequences worth knowing rather than reasons to stop. */
  notes: string[];
};

/**
 * What a customer was actually sent.
 *
 * `reason` is the field that does the work. A status other than `sent` carries
 * one, and the codes an installation produces on purpose — `quiet_hours`,
 * `frequency_cap`, `no_consent` — turn "nothing arrived" into an answer about a
 * decision somebody made rather than a fault nobody can find.
 *
 * There is no message body, deliberately. The record says a notice of a kind
 * happened, not what it said; rendering a template against today's data would
 * show an operator something that was never sent.
 */
export type Delivery = {
  id: string;
  kind: string;
  class: string;
  status: string;
  scheduledAt: string;
  sentAt?: string;
  deferredUntil?: string;
  failureCount: number;
  reason?: string;
  subscriptionId?: string;
  subscriptionSlot?: number;
  subscriptionLabel?: string;
};

export type DeliveryPage = { deliveries: Delivery[] | null; total: number };

export type DeliverySummary = {
  kind: string;
  total: number;
  sent: number;
  failed: number;
  suppressed: number;
  waiting: number;
  lastSentAt?: string;
};

/**
 * What a test send reports back.
 *
 * `queued: false` means an identical test was already waiting to go out, which
 * is what a double-click produces. Nothing new was created and the customer
 * still receives exactly one message.
 */
export type QueuedTest = {
  id?: string;
  status: string;
  queued: boolean;
  scheduledAt?: string;
};

/**
 * One transactional notice an operator may reword.
 *
 * `default` is the shipped wording, which an override replaces and reverting
 * restores. `overrides` holds only the locales somebody has actually rewritten,
 * so a locale missing from it is using the default — which is why reverting is
 * a delete rather than a write of the current text.
 */
export type NoticeVariable = { name: string; purpose: string; sample: string };

export type NoticeOverride = { body: string; updatedAt: string; updatedBy?: string };

export type Notice = {
  code: string;
  variables?: NoticeVariable[];
  default: Record<string, string>;
  overrides?: Record<string, NoticeOverride>;
};

export type NoticePreview = { rendered: string; placeholders?: string[] };

export type NoticeTest = {
  id: string;
  code: string;
  locale: string;
  status: "pending" | "sent" | "failed";
  errorCode?: string;
  requestedAt: string;
  resolvedAt?: string;
};

/**
 * The operator's own advertising measurement.
 *
 * `enabled` is separate from having identifiers on purpose: turning measurement
 * off in a hurry should not mean finding the counter numbers again to turn it
 * back on. `providers` and `verificationNames` are the closed sets this build
 * can render, so the screen offers what exists rather than a text field that
 * fails on save.
 */
export type AnalyticsVerification = { name: string; content: string };

export type AnalyticsSettingsView = {
  enabled?: boolean;
  counters?: Record<string, string>;
  verifications?: AnalyticsVerification[];
  version: number;
  updatedAt?: string;
  updatedBy?: string;
  providers?: string[];
  verificationNames?: string[];
};

/**
 * One settled order with the advertisement it came from.
 *
 * `clickId` is what an advertising platform's offline upload matches on, and it
 * is why this exists: payment happens on the backend, so the browser session
 * that carried it is long gone by the time there is money to attribute.
 */
export type Conversion = {
  orderId: string;
  operation: string;
  state: string;
  currency: string;
  paidMinor: number;
  refundedMinor: number;
  paidAt: string;
  clickId?: string;
  clickSource?: string;
  source?: string;
  medium?: string;
  campaign?: string;
  content?: string;
  term?: string;
};

export type ChannelResult = {
  channel: string;
  medium?: string;
  orders: number;
  /** How many of those orders carry a click identifier — how many can be uploaded. */
  attributedClicks: number;
  currency: string;
  paidMinor: number;
  refundedMinor: number;
};

export type Page<Item> = { items: Item[] | null; nextCursor?: string };
export type Listing<Item> = { items: Item[] | null };

/**
 * Runs a panel mutation and reports the outcome.
 *
 * Every mutation carries the operator's reason in `X-Operator-Reason`. The API
 * refuses the changes that require one, so this hook is where a page collects
 * it rather than each form growing its own field and one of them forgetting.
 *
 * `pending` and `error` are returned rather than thrown, because a failed
 * mutation should leave the operator on the page they were on, looking at what
 * went wrong.
 */
export function useOperatorAction() {
  const translate = useTranslations("admin.states");
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<ApiError | null>(null);

  const run = useCallback(
    async (
      path: string,
      options: {
        method: string;
        body?: unknown;
        reason?: string;
        idempotencyKey?: string;
        /**
         * A submission whose key this request carries, and whose lifecycle the
         * hook manages: retired when the server answered, kept when it did not.
         *
         * Handled here rather than at each call site because the rule is easy
         * to get wrong in both directions and there is no reason for two
         * screens to encode it separately. See `lib/idempotency.ts`.
         */
        submission?: Submission;
      } = {
        method: "POST",
      },
    ): Promise<boolean> => {
      setPending(true);
      setError(null);
      const key = options.idempotencyKey ?? options.submission?.begin();
      try {
        const headers: Record<string, string> = options.reason
          ? operatorReasonHeaders(options.reason)
          : {};
        if (key) {
          headers["Idempotency-Key"] = key;
        }
        await apiFetch(path, {
          method: options.method,
          headers,
          body: options.body === undefined ? undefined : JSON.stringify(options.body),
        });
        options.submission?.settle();
        return true;
      } catch (caught) {
        // A refusal the server produced ends the submission; a transport
        // failure does not, because the request may well have been processed
        // and the retry has to be able to find what it produced.
        options.submission?.settle(caught);
        if (caught instanceof ApiError) {
          setError(caught);
        } else {
          // Nothing came back: the request never left (fetch refused it) or
          // the connection dropped. "Request failed with 0" told the operator
          // nothing; this says what happened, and the console keeps the cause.
          console.error("operator action did not reach the API", caught);
          setError(
            new ApiError(0, {
              status: 0,
              title: "request_not_sent",
              type: "request_not_sent",
              detail: translate("requestNotSent"),
            }),
          );
        }
        return false;
      } finally {
        setPending(false);
      }
    },
    [translate],
  );

  return { run, pending, error, reset: () => setError(null) };
}

/** Formats a duration in seconds as a coarse, readable span. */
export function formatDuration(seconds: number, locale = "en"): string {
  // The coarsest unit that still says something useful, in the reader's own
  // abbreviations: "5m" in English, "5 мин" in Russian.
  const [value, unit] =
    seconds < 60
      ? [seconds, "second"]
      : seconds < 3600
        ? [seconds / 60, "minute"]
        : seconds < 86_400
          ? [seconds / 3600, "hour"]
          : [seconds / 86_400, "day"];
  return new Intl.NumberFormat(locale, { style: "unit", unit, unitDisplay: "narrow" }).format(
    Math.round(value),
  );
}
