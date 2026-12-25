"use client";

import { Alert, AlertDescription, AlertTitle } from "@omniflow/ui/alert";
import { Badge } from "@omniflow/ui/badge";
import { Button } from "@omniflow/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@omniflow/ui/card";
import { DateTimeField } from "@omniflow/ui/date-time-field";
import { Input } from "@omniflow/ui/input";
import { Label } from "@omniflow/ui/label";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@omniflow/ui/select";
import { Skeleton } from "@omniflow/ui/skeleton";
import { Switch } from "@omniflow/ui/switch";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@omniflow/ui/table";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@omniflow/ui/tabs";
import { Mail } from "lucide-react";
import dynamic from "next/dynamic";
import { usePathname, useRouter, useSearchParams } from "next/navigation";
import { useLocale, useTranslations } from "next-intl";
import { useId, useState } from "react";
import useSWR, { mutate as revalidate } from "swr";
import { useEnumLabel } from "@/components/admin/enum-label";
import { PageHeader } from "@/components/admin/resource-table";
import { MinorAmountInput } from "@/components/forms/minor-amount-input";
import { TelegramLogo } from "@/components/icons/telegram";
import { Timestamp } from "@/components/intl/timestamp";
import { type ApiError, fetcher } from "@/lib/api";
import { localized } from "@/lib/localized";
import { formatMoney, type Listing, useOperatorAction } from "@/lib/operations";
import { useSession } from "@/lib/session";
import { ButtonStats } from "./button-stats";
import { CampaignOutcomes } from "./campaign-outcomes";
import { ReferralCommissionFields } from "./referral-commission";
import type {
  AudienceSegment,
  Campaign,
  MessageTemplate,
  ReferralProgram,
  Suppression,
} from "./types";

// The workspace is one long page of independent cards. Everything below the
// campaign list is loaded on demand, so the screen an operator opens first does
// not wait for — or download — the editors, charts, and games further down.
const cardFallback = () => <Skeleton className="h-40 w-full" />;
const AdCampaignsCard = dynamic(
  () => import("./ad-campaigns").then((module) => module.AdCampaignsCard),
  {
    loading: cardFallback,
    ssr: false,
  },
);
const DailyGamesCard = dynamic(
  () => import("./daily-games").then((module) => module.DailyGamesCard),
  {
    loading: cardFallback,
    ssr: false,
  },
);
const EmailDeliveryCard = dynamic(
  () => import("./email-delivery").then((module) => module.EmailDeliveryCard),
  {
    loading: cardFallback,
    ssr: false,
  },
);
const EngagementCard = dynamic(
  () => import("./engagement").then((module) => module.EngagementCard),
  {
    loading: cardFallback,
    ssr: false,
  },
);
const LoyaltyCard = dynamic(() => import("./loyalty-card").then((module) => module.LoyaltyCard), {
  loading: cardFallback,
  ssr: false,
});
const PartnerApplicationsCard = dynamic(
  () => import("./partner-applications").then((module) => module.PartnerApplicationsCard),
  {
    loading: cardFallback,
    ssr: false,
  },
);
const PinnedMessageCard = dynamic(
  () => import("./pinned-message").then((module) => module.PinnedMessageCard),
  {
    loading: cardFallback,
    ssr: false,
  },
);
const ReferralInsightsCard = dynamic(
  () => import("./referral-insights").then((module) => module.ReferralInsightsCard),
  {
    loading: cardFallback,
    ssr: false,
  },
);
const ReferralLevelsCard = dynamic(
  () => import("./referral-levels").then((module) => module.ReferralLevelsCard),
  {
    loading: cardFallback,
    ssr: false,
  },
);
const RemindersCard = dynamic(
  () => import("./reminders-card").then((module) => module.RemindersCard),
  {
    loading: cardFallback,
    ssr: false,
  },
);
const SegmentEditorCard = dynamic(
  () => import("./segment-editor").then((module) => module.SegmentEditorCard),
  {
    loading: cardFallback,
    ssr: false,
  },
);
const TemplateEditorCard = dynamic(
  () => import("./template-editor").then((module) => module.TemplateEditorCard),
  {
    loading: cardFallback,
    ssr: false,
  },
);

/**
 * Campaigns, segments, suppressions, and the referral programme.
 *
 * The screen is built around the moment before a send. A campaign is created in
 * draft with its estimated audience already visible, scheduling is a second
 * action, and the segment's definition is rendered in words beside the count —
 * because the mistake this page exists to prevent is sending the right message
 * to the wrong people, and nobody catches that by reading a segment code.
 */
export function MarketingWorkspace() {
  const translate = useTranslations("admin.marketing");
  const { can } = useSession();
  const search = useSearchParams();
  const router = useRouter();
  const pathname = usePathname();
  const requested = search.get("section");
  const section = (SECTIONS as readonly string[]).includes(requested ?? "")
    ? (requested as Section)
    : "mailings";

  // The section lives in the address, so a link, a reload and the back button
  // all land on the same part of the page. Only the open section is mounted,
  // so the page no longer loads every card's data at once.
  function open(next: string) {
    const query = new URLSearchParams(search.toString());
    query.set("section", next);
    router.replace(`${pathname}?${query.toString()}`, { scroll: false });
  }

  return (
    <div className="flex flex-col gap-5">
      <PageHeader description={translate("description")} title={translate("title")} />
      <Tabs onValueChange={open} value={section}>
        <TabsList className="max-w-full justify-start overflow-x-auto">
          {SECTIONS.map((key) => (
            <TabsTrigger key={key} value={key}>
              {translate(`sections.${key}`)}
            </TabsTrigger>
          ))}
        </TabsList>
        <TabsContent className="mt-4 flex flex-col gap-5" value="mailings">
          <CampaignCard editable={can("marketing.write")} />
          {can("marketing.write") && (
            <TemplateEditorCard onSaved={() => void revalidate("/v1/panel/marketing/templates")} />
          )}
          <RemindersCard editable={can("marketing.write")} />
          <PinnedMessageCard editable={can("marketing.write")} />
          {can("settings.read") && <EmailDeliveryCard editable={can("settings.write")} />}
        </TabsContent>
        <TabsContent className="mt-4 flex flex-col gap-5" value="audiences">
          <SegmentCard />
          {can("marketing.write") && (
            <SegmentEditorCard onSaved={() => void revalidate("/v1/panel/marketing/segments")} />
          )}
          <SuppressionCard editable={can("marketing.write")} />
        </TabsContent>
        <TabsContent className="mt-4 flex flex-col gap-5" value="ads">
          <AdCampaignsCard editable={can("marketing.write")} />
          <ButtonStats />
        </TabsContent>
        <TabsContent className="mt-4 flex flex-col gap-5" value="referrals">
          <ReferralCard editable={can("settings.write")} />
          <ReferralInsightsCard currency="RUB" editable={can("marketing.write")} />
          <ReferralLevelsCard canPay={can("finance.write")} editable={can("marketing.write")} />
          <PartnerApplicationsCard editable={can("marketing.write")} />
          <LoyaltyCard editable={can("marketing.write")} />
        </TabsContent>
        <TabsContent className="mt-4 flex flex-col gap-5" value="engagement">
          <EngagementCard editable={can("marketing.write")} />
          <DailyGamesCard editable={can("marketing.write")} />
        </TabsContent>
      </Tabs>
    </div>
  );
}

/** The page's sections, in the order an operator works through them. */
const SECTIONS = ["mailings", "audiences", "ads", "referrals", "engagement"] as const;
type Section = (typeof SECTIONS)[number];

/** The states an operator can move a campaign into, and from where. */
const TRANSITIONS: Record<string, string[]> = {
  draft: ["scheduled", "cancelled"],
  scheduled: ["cancelled"],
  running: ["paused"],
  paused: ["scheduled", "cancelled"],
};

/**
 * The campaign states a preview can be asked for from.
 *
 * It mirrors the API's own rule rather than replacing it — the server refuses
 * the rest regardless — and exists so the button is absent where it would only
 * ever produce a refusal.
 */
const TESTABLE = ["draft", "scheduled", "paused"];

function CampaignCard({ editable }: { editable: boolean }) {
  const translate = useTranslations("admin.marketing");
  const locale = useLocale();
  const { data, isLoading, mutate } = useSWR<Listing<Campaign>, ApiError>(
    "/v1/panel/marketing/campaigns",
    fetcher,
  );
  const { data: segments } = useSWR<Listing<AudienceSegment>, ApiError>(
    "/v1/panel/marketing/segments",
    fetcher,
  );
  const { data: templates } = useSWR<Listing<MessageTemplate>, ApiError>(
    "/v1/panel/marketing/templates",
    fetcher,
  );
  const { run, pending, error } = useOperatorAction();

  const [form, setForm] = useState({
    channel: "telegram",
    name: "",
    segmentId: "",
    templateId: "",
  });
  const [schedule, setSchedule] = useState<Record<string, string>>({});
  // Which language was last previewed, per campaign. It confirms the button did
  // something, because what it did happens in another application.
  const [tested, setTested] = useState<Record<string, string>>({});
  const nameId = useId();
  const scheduleId = useId();

  const campaigns = data?.items ?? [];
  const availableSegments = segments?.items ?? [];
  // The bot sends campaigns under the marketing policy only, so a service
  // template cannot go out on Telegram; the API refuses the pair.
  const availableTemplates = (templates?.items ?? []).filter(
    (template) => form.channel !== "telegram" || template.class === "marketing",
  );
  const chosen = availableSegments.find((segment) => segment.id === form.segmentId);

  async function create() {
    const created = await run("/v1/panel/marketing/campaigns", {
      method: "POST",
      body: form,
      reason: translate("campaigns.reason"),
    });
    if (created) {
      setForm({ channel: "telegram", name: "", segmentId: "", templateId: "" });
      mutate();
    }
  }

  /**
   * Queues one copy of the campaign's message for the operator group.
   *
   * It goes nowhere near the audience: the API records it in its own table, so
   * the counters beside the campaign do not move and nobody is removed from the
   * send by having already "received" it. Delivery is the bot's, so the button
   * reports that the preview was queued rather than that it arrived.
   */
  async function sendTest(campaign: Campaign, locale: "en" | "ru") {
    const queued = await run(`/v1/panel/marketing/campaigns/${campaign.id}/test`, {
      method: "POST",
      body: { locale },
      reason: translate("campaigns.testReason"),
    });
    if (queued) {
      setTested({ ...tested, [campaign.id]: locale });
    }
  }

  async function move(campaign: Campaign, state: string) {
    const moved = await run(`/v1/panel/marketing/campaigns/${campaign.id}/state`, {
      method: "POST",
      body: {
        state,
        scheduledFor:
          state === "scheduled" && schedule[campaign.id]
            ? new Date(schedule[campaign.id]).toISOString()
            : undefined,
      },
      reason: translate("campaigns.reason"),
    });
    if (moved) {
      mutate();
    }
  }

  return (
    <Card>
      <CardHeader>
        <CardTitle>{translate("campaigns.title")}</CardTitle>
        <CardDescription>{translate("campaigns.description")}</CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-4">
        {isLoading ? <Skeleton className="h-32 w-full" /> : null}

        {editable ? (
          <div className="flex flex-col gap-3 rounded-md border border-dashed bg-well p-4">
            <p className="font-medium text-sm">{translate("campaigns.newTitle")}</p>
            <div className="grid gap-3 sm:grid-cols-4 items-end">
              <div className="flex flex-col gap-1">
                <Label htmlFor={`${nameId}-channel`}>{translate("campaigns.channel")}</Label>
                <Select
                  onValueChange={(channel) => setForm({ ...form, channel, templateId: "" })}
                  value={form.channel}
                >
                  <SelectTrigger id={`${nameId}-channel`}>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="telegram">
                      <span className="inline-flex items-center gap-2">
                        <TelegramLogo className="size-4 text-[#229ED9]" />
                        {translate("campaigns.channels.telegram")}
                      </span>
                    </SelectItem>
                    <SelectItem value="email">
                      <span className="inline-flex items-center gap-2">
                        <Mail aria-hidden className="size-4 text-muted-foreground" />
                        {translate("campaigns.channels.email")}
                      </span>
                    </SelectItem>
                  </SelectContent>
                </Select>
              </div>
              <div className="flex flex-col gap-1">
                <Label htmlFor={nameId}>{translate("campaigns.name")}</Label>
                <Input
                  id={nameId}
                  onChange={(event) => setForm({ ...form, name: event.target.value })}
                  value={form.name}
                />
              </div>
              <div className="flex flex-col gap-1">
                <Label htmlFor={`${nameId}-segment`}>{translate("campaigns.segment")}</Label>
                {/* The live size sits in the option itself: choosing an audience
                    without seeing how many people are in it is the mistake this
                    whole screen is arranged to prevent. */}
                <Select
                  onValueChange={(segmentId) => setForm({ ...form, segmentId })}
                  value={form.segmentId}
                >
                  <SelectTrigger id={`${nameId}-segment`}>
                    <SelectValue placeholder={translate("campaigns.choose")} />
                  </SelectTrigger>
                  <SelectContent>
                    {availableSegments.map((segment) => (
                      <SelectItem key={segment.id} value={segment.id}>
                        {localized(locale, segment.nameEn, segment.nameRu, segment.code)} (
                        {segment.size})
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
              <div className="flex flex-col gap-1">
                <Label htmlFor={`${nameId}-template`}>{translate("campaigns.template")}</Label>
                <Select
                  onValueChange={(templateId) => setForm({ ...form, templateId })}
                  value={form.templateId}
                >
                  <SelectTrigger id={`${nameId}-template`}>
                    <SelectValue placeholder={translate("campaigns.choose")} />
                  </SelectTrigger>
                  <SelectContent>
                    {availableTemplates.map((template) => (
                      <SelectItem key={template.id} value={template.id}>
                        {template.code}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
            </div>

            {/* The preview: who this reaches, in words, before anything is
                created. A segment code tells an operator nothing about whether
                they picked the right one. */}
            {chosen ? (
              <Alert>
                <AlertTitle>{translate("campaigns.preview", { count: chosen.size })}</AlertTitle>
                <AlertDescription>
                  <ul className="list-inside list-disc">
                    {(chosen.explain ?? []).map((line) => (
                      <li key={line}>{line}</li>
                    ))}
                  </ul>
                </AlertDescription>
              </Alert>
            ) : null}

            <Button
              className="self-start"
              disabled={pending || !form.name || !form.segmentId || !form.templateId}
              onClick={create}
              type="button"
            >
              {translate("campaigns.createDraft")}
            </Button>
          </div>
        ) : null}

        {campaigns.length === 0 && !isLoading ? (
          <p className="text-muted-foreground text-sm">{translate("campaigns.empty")}</p>
        ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{translate("campaigns.name")}</TableHead>
                <TableHead>{translate("campaigns.status")}</TableHead>
                <TableHead className="text-right">{translate("campaigns.audience")}</TableHead>
                <TableHead className="text-right">{translate("campaigns.results")}</TableHead>
                <TableHead />
              </TableRow>
            </TableHeader>
            <TableBody>
              {campaigns.map((campaign) => (
                <TableRow key={campaign.id}>
                  <TableCell>
                    <span className="font-medium">{campaign.name}</span>
                    <p className="font-mono text-muted-foreground text-xs">
                      {campaign.segmentCode} · {campaign.templateCode} ·{" "}
                      <span className="inline-flex items-center gap-1 align-middle">
                        {campaign.channel === "email" ? (
                          <Mail aria-hidden className="size-3" />
                        ) : (
                          <TelegramLogo className="size-3 text-[#229ED9]" />
                        )}
                        {translate(`campaigns.channels.${campaign.channel ?? "telegram"}`)}
                      </span>
                    </p>
                  </TableCell>
                  <TableCell>
                    <Badge variant={campaign.status === "failed" ? "danger" : "neutral"}>
                      {translate(`campaigns.states.${campaign.status}`)}
                    </Badge>
                    {campaign.scheduledFor ? (
                      <p className="text-muted-foreground text-xs">
                        <Timestamp value={campaign.scheduledFor} />
                      </p>
                    ) : null}
                  </TableCell>
                  <TableCell className="text-right">{campaign.estimatedAudience}</TableCell>
                  <TableCell className="text-right text-xs">
                    {/* Suppressed is shown beside sent rather than folded into
                        it: "we did not message these people on purpose" is a
                        different fact from a failure. */}
                    {translate("campaigns.counts", {
                      failed: campaign.failedCount,
                      sent: campaign.sentCount,
                      suppressed: campaign.suppressedCount,
                    })}
                    {campaign.status !== "draft" ? (
                      <div>
                        <CampaignOutcomes campaignId={campaign.id} />
                      </div>
                    ) : null}
                  </TableCell>
                  <TableCell className="text-right">
                    {editable ? (
                      <div className="flex flex-wrap items-center justify-end gap-2">
                        {(TRANSITIONS[campaign.status] ?? []).includes("scheduled") ? (
                          <DateTimeField
                            className="w-56"
                            // A campaign cannot be scheduled into the past, and
                            // the calendar refuses it rather than letting the
                            // API do so after the operator has committed.
                            fromDate={new Date()}
                            hourLabel={translate("campaigns.scheduleHour")}
                            id={`${scheduleId}-${campaign.id}`}
                            minuteLabel={translate("campaigns.scheduleMinute")}
                            onChange={(value) => setSchedule({ ...schedule, [campaign.id]: value })}
                            placeholder={translate("campaigns.scheduleFor")}
                            value={schedule[campaign.id] ?? ""}
                          />
                        ) : null}
                        {/* A preview is only offered while the decision to send
                            is still open. Once a campaign has completed or been
                            cancelled its copy in the operator group would read
                            as though it might still go out. */}
                        {TESTABLE.includes(campaign.status)
                          ? (["en", "ru"] as const).map((locale) => (
                              <Button
                                disabled={pending}
                                key={locale}
                                onClick={() => sendTest(campaign, locale)}
                                size="sm"
                                type="button"
                                variant="outline"
                              >
                                {translate("campaigns.actions.test", {
                                  locale: locale.toUpperCase(),
                                })}
                              </Button>
                            ))
                          : null}
                        {tested[campaign.id] ? (
                          <span className="text-muted-foreground text-xs">
                            {translate("campaigns.testQueued", {
                              locale: tested[campaign.id].toUpperCase(),
                            })}
                          </span>
                        ) : null}
                        {(TRANSITIONS[campaign.status] ?? []).map((state) => (
                          <Button
                            disabled={pending || (state === "scheduled" && !schedule[campaign.id])}
                            key={state}
                            onClick={() => move(campaign, state)}
                            size="sm"
                            type="button"
                            variant={state === "cancelled" ? "ghost" : "default"}
                          >
                            {translate(`campaigns.actions.${state}`)}
                          </Button>
                        ))}
                      </div>
                    ) : null}
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        )}
        {error ? (
          <p className="text-destructive text-sm" role="alert">
            {error.code === "blocker_scan_required"
              ? translate("campaigns.blockerScanRequired")
              : error.status === 403
                ? translate("campaigns.sendForbidden")
                : translate("campaigns.moveFailed")}
          </p>
        ) : null}
      </CardContent>
    </Card>
  );
}

function SegmentCard() {
  const translate = useTranslations("admin.marketing");
  const locale = useLocale();
  const { data, isLoading } = useSWR<Listing<AudienceSegment>, ApiError>(
    "/v1/panel/marketing/segments",
    fetcher,
  );
  const segments = data?.items ?? [];

  return (
    <Card>
      <CardHeader>
        <CardTitle>{translate("segments.title")}</CardTitle>
        <CardDescription>{translate("segments.description")}</CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-3">
        {isLoading ? <Skeleton className="h-24 w-full" /> : null}
        {segments.map((segment) => (
          <div className="flex flex-col gap-1 rounded-md border bg-well p-4" key={segment.id}>
            <div className="flex items-center gap-2">
              <span className="font-medium">
                {localized(locale, segment.nameEn, segment.nameRu, segment.code)}
              </span>
              <Badge variant="outline">{segment.code}</Badge>
              <Badge className="ml-auto" variant="neutral">
                {translate("segments.size", { count: segment.size })}
              </Badge>
            </div>
            {/* The definition in words, generated from the filters, so it
                cannot describe something the query does not do. */}
            <ul className="list-inside list-disc text-muted-foreground text-sm">
              {(segment.explain ?? []).map((line) => (
                <li key={line}>{line}</li>
              ))}
            </ul>
          </div>
        ))}
      </CardContent>
    </Card>
  );
}

function SuppressionCard({ editable }: { editable: boolean }) {
  const translate = useTranslations("admin.marketing");
  const label = useEnumLabel();
  const { data, isLoading, mutate } = useSWR<Listing<Suppression>, ApiError>(
    "/v1/panel/marketing/suppressions",
    fetcher,
  );
  const { run, pending } = useOperatorAction();
  const suppressions = data?.items ?? [];

  return (
    <Card>
      <CardHeader>
        <CardTitle>{translate("suppressions.title")}</CardTitle>
        <CardDescription>{translate("suppressions.description")}</CardDescription>
      </CardHeader>
      <CardContent>
        {isLoading ? <Skeleton className="h-20 w-full" /> : null}
        {suppressions.length === 0 && !isLoading ? (
          <p className="text-muted-foreground text-sm">{translate("suppressions.empty")}</p>
        ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{translate("suppressions.customer")}</TableHead>
                <TableHead>{translate("suppressions.reason")}</TableHead>
                <TableHead />
              </TableRow>
            </TableHeader>
            <TableBody>
              {suppressions.map((suppression) => (
                <TableRow key={suppression.customerId}>
                  <TableCell className="font-mono text-xs">{suppression.customerId}</TableCell>
                  <TableCell>
                    {label("suppressionReason", suppression.reason)}
                    {suppression.note ? (
                      <p className="text-muted-foreground text-xs">{suppression.note}</p>
                    ) : null}
                  </TableCell>
                  <TableCell className="text-right">
                    {editable ? (
                      <Button
                        disabled={pending}
                        onClick={async () => {
                          const removed = await run(
                            `/v1/panel/marketing/suppressions/${suppression.customerId}`,
                            { method: "DELETE", reason: translate("suppressions.reasonHeader") },
                          );
                          if (removed) {
                            mutate();
                          }
                        }}
                        size="sm"
                        type="button"
                        variant="ghost"
                      >
                        {translate("suppressions.remove")}
                      </Button>
                    ) : null}
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        )}
      </CardContent>
    </Card>
  );
}

function ReferralCard({ editable }: { editable: boolean }) {
  const translate = useTranslations("admin.marketing");
  const locale = useLocale();
  const { data, isLoading, mutate } = useSWR<ReferralProgram, ApiError>(
    "/v1/panel/marketing/referrals",
    fetcher,
  );
  const { run, pending, error } = useOperatorAction();
  const [form, setForm] = useState<ReferralProgram | null>(null);
  const inviterId = useId();
  const inviteeId = useId();
  const capId = useId();
  const validityId = useId();
  const enabledId = useId();

  const program = form ?? data;
  if (isLoading || !program) {
    return <Skeleton className="h-48 w-full" />;
  }

  function update(patch: Partial<ReferralProgram>) {
    setForm({ ...(program as ReferralProgram), ...patch });
  }

  async function save() {
    const saved = await run("/v1/panel/marketing/referrals", {
      method: "PUT",
      body: program,
      reason: translate("referrals.reason"),
    });
    if (saved) {
      setForm(null);
      mutate();
    }
  }

  // Enabling a programme that pays nothing is refused by the API. Saying so
  // here means the operator learns it before pressing save rather than after.
  const payless =
    program.enabled &&
    program.inviterRewardMinor === 0 &&
    program.inviteeRewardMinor === 0 &&
    !program.inviterRewardDays &&
    !program.inviteeRewardDays &&
    !program.commissionBps &&
    !program.firstPaymentCommissionBps &&
    !(program.commissionTiers ?? []).some((tier) => tier.bps > 0);

  return (
    <Card>
      <CardHeader>
        <CardTitle>{translate("referrals.title")}</CardTitle>
        <CardDescription>{translate("referrals.description")}</CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-4">
        <div className="flex flex-wrap items-center gap-3">
          <Switch
            checked={program.enabled}
            disabled={!editable}
            id={enabledId}
            onCheckedChange={(enabled) => update({ enabled })}
          />
          <Label htmlFor={enabledId}>{translate("referrals.enabled")}</Label>
          <Badge className="ml-auto" variant="outline">
            {program.currency}
          </Badge>
        </div>

        <ReferralCommissionFields editable={editable} program={program} update={update} />

        {payless ? (
          <Alert variant="danger">
            <AlertTitle>{translate("referrals.paylessTitle")}</AlertTitle>
            <AlertDescription>{translate("referrals.payless")}</AlertDescription>
          </Alert>
        ) : null}

        <div className="grid gap-3 sm:grid-cols-4">
          <div className="flex flex-col gap-1">
            <Label htmlFor={inviterId}>{translate("referrals.inviterReward")}</Label>
            <MinorAmountInput
              currency={program.currency}
              disabled={!editable}
              id={inviterId}
              onChange={(event) => update({ inviterRewardMinor: Number(event.target.value) || 0 })}
              value={String(program.inviterRewardMinor)}
            />
          </div>
          <div className="flex flex-col gap-1">
            <Label htmlFor={inviteeId}>{translate("referrals.inviteeReward")}</Label>
            <MinorAmountInput
              currency={program.currency}
              disabled={!editable}
              id={inviteeId}
              onChange={(event) => update({ inviteeRewardMinor: Number(event.target.value) || 0 })}
              value={String(program.inviteeRewardMinor)}
            />
          </div>
          <div className="flex flex-col gap-1">
            <Label htmlFor={`${inviterId}-days`}>{translate("referrals.inviterDays")}</Label>
            <Input
              disabled={!editable}
              id={`${inviterId}-days`}
              inputMode="numeric"
              onChange={(event) => update({ inviterRewardDays: Number(event.target.value) || 0 })}
              value={String(program.inviterRewardDays ?? 0)}
            />
          </div>
          <div className="flex flex-col gap-1">
            <Label htmlFor={`${inviteeId}-days`}>{translate("referrals.inviteeDays")}</Label>
            <Input
              disabled={!editable}
              id={`${inviteeId}-days`}
              inputMode="numeric"
              onChange={(event) => update({ inviteeRewardDays: Number(event.target.value) || 0 })}
              value={String(program.inviteeRewardDays ?? 0)}
            />
          </div>
          <div className="flex flex-col gap-1">
            <Label htmlFor={capId}>{translate("referrals.cap")}</Label>
            {/* Empty means no cap, and an uncapped scheme is the one that gets
                farmed — so the hint says so rather than leaving it blank. */}
            <Input
              disabled={!editable}
              id={capId}
              inputMode="numeric"
              onChange={(event) =>
                update({ inviterRewardCap: Number(event.target.value) || undefined })
              }
              placeholder={translate("referrals.capPlaceholder")}
              value={program.inviterRewardCap ? String(program.inviterRewardCap) : ""}
            />
          </div>
          <div className="flex flex-col gap-1">
            <Label htmlFor={validityId}>{translate("referrals.validity")}</Label>
            <Input
              disabled={!editable}
              id={validityId}
              inputMode="numeric"
              onChange={(event) =>
                update({ attributionValidityDays: Number(event.target.value) || 0 })
              }
              value={String(program.attributionValidityDays)}
            />
          </div>
        </div>

        {/* What the current configuration actually produced, so a change is made
            against evidence rather than against a guess. */}
        <div className="grid gap-3 rounded-md border bg-well p-4 text-sm sm:grid-cols-4">
          <Figure label={translate("referrals.attributed")} value={program.record.attributed} />
          <Figure label={translate("referrals.qualified")} value={program.record.qualified} />
          <Figure label={translate("referrals.rejected")} value={program.record.rejected} />
          <Figure
            label={translate("referrals.rewarded")}
            value={formatMoney(program.record.rewardedMinor, program.currency, locale)}
          />
        </div>

        {error ? <p className="text-destructive text-sm">{translate("saveFailed")}</p> : null}
        {editable ? (
          <Button
            className="self-start"
            disabled={pending || form === null || payless}
            onClick={save}
            type="button"
          >
            {translate("save")}
          </Button>
        ) : null}
      </CardContent>
    </Card>
  );
}

function Figure({ label, value }: { label: string; value: number | string }) {
  return (
    <div className="flex flex-col">
      <span className="text-muted-foreground text-xs">{label}</span>
      <span className="font-medium tabular-nums">{value}</span>
    </div>
  );
}
