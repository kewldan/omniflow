"use client";

import { Button } from "@omniflow/ui/button";
import { cn } from "@omniflow/ui/lib/utils";
import { toast } from "@omniflow/ui/toast";
import { Check, Copy, Download, ExternalLink } from "lucide-react";
import Link from "next/link";
import { useParams } from "next/navigation";
import { useTranslations } from "next-intl";
import { type ReactNode, useEffect, useRef, useState } from "react";
import useSWR from "swr";

import { DeviceFrameArt } from "@/components/account/device-frame";
import { PlatformIcon, plainLabel } from "@/components/account/platform-icon";
import { AccountNotice, ListSkeleton, SlowWaitNotice } from "@/components/account/state";
import { QrCode } from "@/components/qr-code";
import { type ApiError, fetcher } from "@/lib/api";
import { clientLogo } from "@/lib/client-apps";
import { browserDeviceFrame, type DeviceFrame, deviceFrame } from "@/lib/device-frame";
import { useBytes } from "@/lib/format";
import { POLLING, type PollingPolicy, useBoundedPolling } from "@/lib/polling";
import { openInTelegramBrowser } from "@/lib/tma";

/**
 * A store link, or an installer this installation serves from its own
 * address — for a customer who cannot open GitHub or the vendor's site without
 * the VPN they are trying to install.
 */
type ClientDownload = {
  kind: "store" | "file";
  label: string;
  /** Absolute for a store link; a path on this installation for a file. */
  url: string;
  version?: string;
  fileName?: string;
  sizeBytes?: number;
};

type Client = {
  name: string;
  deepLink: string;
  downloadUrl?: string;
  instructions?: string;
  downloads: ClientDownload[];
};

type Connection = {
  /** Empty when the operator hides the bare link; see `linkHidden`. */
  subscriptionUrl: string;
  linkHidden: boolean;
  /** The same link on the operator's alternative origins. */
  mirrors: { label: string; url: string }[];
  platform: string;
  /**
   * The platforms this installation documents, with their labels already
   * resolved to the customer's language.
   *
   * They arrive as text rather than as message keys because the catalogue is
   * operator-editable: somebody who adds a platform from the panel cannot add a
   * key to a compiled catalogue. The same is true of a client's instructions.
   */
  platforms: { slug: string; label: string }[];
  clients: Client[];
};

type Device = {
  handle: string;
  name?: string;
  modelName?: string;
  platform?: string;
  alias?: string;
};

/**
 * How long the screen watches for the new device. Shorter than an order's
 * wait: a client that was going to connect does so within a minute or two, and
 * each look asks the upstream panel.
 */
const WATCH: PollingPolicy = {
  ceilingMs: 4 * 60_000,
  initialMs: 4_000,
  maxMs: 15_000,
  slowAfterMs: 60_000,
};

/** How a chosen option is marked — the same way the subscription tabs and the periods are. */
const CHOSEN = "border-primary bg-accent/40";

/** The platform this browser runs on, in the catalogue's own words, or "". */
function browserPlatform(userAgent: string, touchPoints: number): string {
  const agent = userAgent.toLowerCase();
  if (/iphone|ipad|ipod/.test(agent) || (agent.includes("macintosh") && touchPoints > 1)) {
    return "ios";
  }
  if (agent.includes("android")) {
    return "android";
  }
  if (agent.includes("windows")) {
    return "windows";
  }
  if (agent.includes("macintosh")) {
    return "macos";
  }
  return agent.includes("linux") ? "linux" : "";
}

/** The picture for a platform chosen from the list, when it is not this device. */
function platformFrame(slug: string): DeviceFrame {
  const value = slug.toLowerCase();
  if (value.includes("tv")) {
    return deviceFrame("tvOS", "");
  }
  if (value.includes("ios") || value.includes("iphone")) {
    return deviceFrame("iOS", "");
  }
  if (value.includes("win")) {
    return deviceFrame("Windows", "");
  }
  if (value.includes("mac")) {
    return deviceFrame("macOS", "");
  }
  return value.includes("linux") ? deviceFrame("Linux", "") : deviceFrame("Android", "");
}

/**
 * The connect-a-device screen.
 *
 * Connecting is three things in a fixed order — get the app, give it the
 * subscription, switch it on — and the screen is those three, numbered, for
 * the device in the picture at the top. It used to lay every platform, every
 * application, the QR code, the link and its mirrors out at once, with a
 * paragraph above them explaining which to press.
 *
 * The device is this one unless the customer says otherwise: the browser knows
 * what it runs on, and somebody who opens this page on their phone is nearly
 * always setting up that phone. For another device the second step becomes a
 * code to scan, because a button that opens an app here is no use there.
 *
 * The last step is not taken on trust. Once the subscription has been handed
 * over, the screen watches the device list and says so when the new device
 * shows up, drawn as what it is.
 */
export default function ConnectPage() {
  const translate = useTranslations("account");
  const params = useParams<{ subscriptionId: string }>();

  // What this browser runs on. Read after mount: the server has no user agent
  // worth trusting, and the first request waits for it so the screen does not
  // open on one platform and jump to another.
  const [here, setHere] = useState<{ frame: DeviceFrame; platform: string } | null>(null);
  const [elsewhere, setElsewhere] = useState(false);
  const [picked, setPicked] = useState("");
  const [app, setApp] = useState(0);
  const [handed, setHanded] = useState(false);
  useEffect(() => {
    const query = new URLSearchParams(window.location.search).get("platform") ?? "";
    const platform = browserPlatform(navigator.userAgent, navigator.maxTouchPoints);
    setHere({
      frame: browserDeviceFrame(navigator.userAgent, navigator.maxTouchPoints),
      platform,
    });
    // A link that names a platform — the bot's buttons do — is a choice
    // already made, and wins over what the browser happens to be.
    if (query && query !== platform) {
      setElsewhere(true);
      setPicked(query);
    } else if (!platform) {
      setElsewhere(true);
    }
  }, []);

  const asked = elsewhere ? picked : (here?.platform ?? "");
  const query = asked ? `?platform=${encodeURIComponent(asked)}` : "";
  const [provisioning, setProvisioning] = useState(false);
  const polling = useBoundedPolling(provisioning);
  // Read inside SWR's retry callback, which outlives the render it was made in.
  const pollingRef = useRef(polling);
  useEffect(() => {
    pollingRef.current = polling;
  });
  const base = `/v1/account/subscriptions/${params.subscriptionId}`;
  const { data, error, isLoading, mutate } = useSWR<Connection, ApiError>(
    here ? `${base}/connection${query}` : null,
    fetcher,
    {
      keepPreviousData: true,
      // "Still being set up" is a stage, not a failure. A customer who just
      // paid lands here while the worker is provisioning, and the screen has
      // to turn into the link on its own when it is ready rather than sit on
      // a notice that tells them to come back later. Nothing else is worth
      // polling: an outage or a genuine error does not clear on a timer. The
      // wait is bounded (lib/polling.ts): it backs off, says when it has
      // become unusual, and stops rather than asking forever.
      shouldRetryOnError: (failure: ApiError) => failure.status === 409,
      onErrorRetry: (failure: ApiError, _key, _config, revalidate, { retryCount }) => {
        if (failure.status !== 409) {
          return;
        }
        if (pollingRef.current.stopped) {
          return;
        }
        setTimeout(
          () => void revalidate({ retryCount }),
          pollingRef.current.delay || POLLING.initialMs,
        );
      },
    },
  );
  const waiting = error?.status === 409;
  useEffect(() => {
    setProvisioning(waiting);
  }, [waiting]);

  // A catalogue that does not document this device's platform answers with
  // its first one; then "this device" is not on offer and the list is.
  const known = Boolean(here?.platform && data?.platforms.some((p) => p.slug === here.platform));
  const other = elsewhere || !known;

  // The devices as they were when the screen opened, and — once the
  // subscription has been handed over, or a code is on screen for another
  // device to scan — the list again, until one appears that was not there.
  const watching = handed || (other && Boolean(data) && !data?.linkHidden);
  const watch = useBoundedPolling(watching, WATCH);
  const { data: devices } = useSWR<{ items: Device[] }, ApiError>(
    data ? `${base}/devices` : null,
    fetcher,
    { refreshInterval: watch.delay, shouldRetryOnError: false },
  );
  const [baseline, setBaseline] = useState<Set<string> | null>(null);
  useEffect(() => {
    if (devices) {
      setBaseline((known) => known ?? new Set(devices.items.map((device) => device.handle)));
    }
  }, [devices]);
  const arrived = baseline
    ? devices?.items.find((device) => !baseline.has(device.handle))
    : undefined;

  if (!here || isLoading) {
    return <ListSkeleton rows={3} />;
  }
  if (error && !data) {
    const pending = error.status === 409;
    const offline = error.status === 503;
    if (pending && polling.slow) {
      return (
        <SlowWaitNotice
          onCheckAgain={() => {
            polling.restart();
            void mutate();
          }}
          reference={params.subscriptionId}
          stopped={polling.stopped}
        />
      );
    }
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
  if (!data) {
    return null;
  }

  const client: Client | undefined = data.clients[Math.min(app, data.clients.length - 1)];
  const link = data.linkHidden ? "" : data.subscriptionUrl;
  const frame = arrived
    ? deviceFrame(arrived.platform, arrived.name)
    : other
      ? platformFrame(data.platform)
      : here.frame;
  // What the device in the picture shows: its home screen with the client's
  // icon on it, the client open, and the client connected.
  const stage = arrived ? "connected" : handed ? "open" : "home";
  // A phone or a tablet has a camera to point at the code; a computer or a
  // television is given the link another way, and is told so.
  const scans = ["phone", "flip", "fold", "tablet"].includes(frame.shape);

  return (
    <div className="animate-step-in space-y-4">
      <section className="space-y-4 rounded-xl border border-border bg-card p-5">
        <DeviceFrameArt
          className="mx-auto block"
          frame={frame}
          initial={client?.name}
          logo={client ? clientLogo(client.name) : undefined}
          scene={stage}
          size={200}
        />
        {!arrived && (
          <p className="flex items-center justify-center gap-2 font-semibold text-[15px]">
            <PlatformIcon className="size-4" platform={data.platform} />
            {plainLabel(
              data.platforms.find((option) => option.slug === data.platform)?.label ??
                data.platform,
            )}
          </p>
        )}
        {arrived ? (
          <div className="space-y-1 text-center">
            <p className="font-semibold text-[17px]">{translate("connect.connected")}</p>
            <p className="text-[13px] text-muted-foreground">
              {arrived.alias || arrived.modelName || arrived.name || translate("devices.unknown")}
            </p>
          </div>
        ) : (
          <>
            {known && (
              <fieldset className="flex justify-center gap-2">
                <legend className="sr-only">{translate("connect.where")}</legend>
                <Button
                  aria-pressed={!other}
                  className={cn("rounded-full", !other && CHOSEN)}
                  onClick={() => {
                    setElsewhere(false);
                    setApp(0);
                  }}
                  size="sm"
                  variant="outline"
                >
                  {translate("connect.whereHere")}
                </Button>
                <Button
                  aria-pressed={other}
                  className={cn("rounded-full", other && CHOSEN)}
                  onClick={() => {
                    setElsewhere(true);
                    setApp(0);
                  }}
                  size="sm"
                  variant="outline"
                >
                  {translate("connect.whereOther")}
                </Button>
              </fieldset>
            )}
            {other && (
              <fieldset className="flex flex-wrap justify-center gap-2">
                <legend className="sr-only">{translate("connect.platform")}</legend>
                {data.platforms.map((option) => (
                  <Button
                    aria-pressed={option.slug === data.platform}
                    className={cn("rounded-full", option.slug === data.platform && CHOSEN)}
                    key={option.slug}
                    onClick={() => {
                      setPicked(option.slug);
                      setApp(0);
                    }}
                    size="sm"
                    variant="outline"
                  >
                    <PlatformIcon platform={option.slug} />
                    {plainLabel(option.label)}
                  </Button>
                ))}
              </fieldset>
            )}
          </>
        )}
      </section>

      {arrived ? (
        <div className="space-y-2">
          <Button asChild className="w-full" size="lg">
            <Link href="/account">{translate("connect.done")}</Link>
          </Button>
          <Button
            className="w-full"
            onClick={() => {
              setBaseline(new Set(devices?.items.map((device) => device.handle)));
              setHanded(false);
              watch.restart();
            }}
            size="lg"
            variant="outline"
          >
            {translate("connect.another")}
          </Button>
        </div>
      ) : !client ? (
        <>
          <AccountNotice
            description={translate("connect.noClientsDescription")}
            title={translate("connect.noClients")}
            variant="offline"
          />
          {link && <CopyLink value={link} />}
        </>
      ) : (
        <>
          <Step
            number={1}
            title={translate(other ? "connect.stepInstallOther" : "connect.stepInstall")}
          >
            {data.clients.length > 1 && (
              <fieldset className="flex flex-wrap gap-2">
                <legend className="sr-only">{translate("connect.app")}</legend>
                {data.clients.map((candidate, index) => (
                  <Button
                    aria-pressed={candidate === client}
                    className={cn("rounded-full", candidate === client && CHOSEN)}
                    key={candidate.name}
                    onClick={() => setApp(index)}
                    size="sm"
                    variant="outline"
                  >
                    <ClientIcon name={candidate.name} />
                    {candidate.name}
                    {index === 0 && (
                      <span className="text-[11px] text-muted-foreground">
                        {translate("connect.recommended")}
                      </span>
                    )}
                  </Button>
                ))}
              </fieldset>
            )}
            {/* An operator who wrote their own instructions for this client
                knows something the generic line does not; theirs stands in
                for it rather than beside it. */}
            <p className="whitespace-pre-line text-[13.5px] text-muted-foreground leading-snug">
              {client.instructions?.trim() || translate("connect.step1", { app: client.name })}
            </p>
            <Downloads client={client} />
            {client.downloads?.some((item) => item.kind === "file") ? (
              <p className="text-[12px] text-muted-foreground leading-relaxed">
                {translate("connect.downloadsHint")}
              </p>
            ) : null}
          </Step>

          <Step
            number={2}
            title={translate(
              other ? (scans ? "connect.stepScan" : "connect.stepCarry") : "connect.stepAdd",
            )}
          >
            {other ? (
              link ? (
                <>
                  <div
                    className="mx-auto flex items-center justify-center overflow-hidden rounded-xl border border-border bg-white"
                    style={{ height: 160, width: 160 }}
                  >
                    <QrCode alt={translate("connect.qrAlt")} value={link} />
                  </div>
                  <p className="text-center text-[12.5px] text-muted-foreground leading-relaxed">
                    {translate(scans ? "connect.qrHint" : "connect.carryHint")}
                  </p>
                  <CopyLink value={link} />
                </>
              ) : (
                <p className="text-[12.5px] text-muted-foreground leading-relaxed">
                  {translate("connect.linkHiddenOther")}
                </p>
              )
            ) : (
              <>
                <Button asChild className="w-full" size="lg">
                  {/* Deep links leave the page for an application, so they are
                      ordinary anchors rather than router navigations. The scheme
                      is validated by the API against an allowlist before it is
                      ever stored — see internal/commerce. */}
                  <a href={client.deepLink} onClick={() => setHanded(true)} rel="noreferrer">
                    <ClientIcon name={client.name} />
                    {translate("connect.addTo", { app: client.name })}
                    <ExternalLink aria-hidden />
                  </a>
                </Button>
                {link ? (
                  <>
                    <p className="text-[12.5px] text-muted-foreground leading-relaxed">
                      {translate("connect.step3")}
                    </p>
                    <CopyLink onCopied={() => setHanded(true)} value={link} />
                  </>
                ) : (
                  <p className="text-[12.5px] text-muted-foreground leading-relaxed">
                    {translate("connect.linkHidden")}
                  </p>
                )}
              </>
            )}
          </Step>

          <Step number={3} title={translate("connect.stepEnable")}>
            <p className="text-[13.5px] text-muted-foreground leading-snug">
              {translate("connect.enableHint", { app: client.name })}
            </p>
            {watching && (
              <p
                className={cn(
                  "flex items-start gap-2 text-[12.5px] leading-relaxed",
                  watch.slow ? "text-warning" : "text-muted-foreground",
                )}
                role="status"
              >
                {!watch.slow && (
                  <span
                    aria-hidden
                    className="mt-1.5 size-2 shrink-0 animate-pulse rounded-full bg-primary"
                  />
                )}
                {translate(watch.slow ? "connect.waitingSlow" : "connect.waiting")}
              </p>
            )}
          </Step>

          {link && data.mirrors.length > 0 ? <Mirrors mirrors={data.mirrors} /> : null}
        </>
      )}
    </div>
  );
}

/** One numbered step: what to do, and the controls that do it. */
function Step({ children, number, title }: { children: ReactNode; number: number; title: string }) {
  return (
    <section className="space-y-3 rounded-xl border border-border bg-card p-4">
      <h2 className="flex items-center gap-3 font-semibold text-[15px]">
        <span
          aria-hidden
          className="flex size-[21px] shrink-0 items-center justify-center rounded-full bg-muted font-semibold text-[12px] text-muted-foreground"
        >
          {number}
        </span>
        {title}
      </h2>
      {children}
    </section>
  );
}

/** The client's own icon, small, beside its name; nothing where the panel carries none. */
function ClientIcon({ name }: { name: string }) {
  const logo = clientLogo(name);
  if (!logo) {
    return null;
  }
  return (
    // biome-ignore lint/performance/noImgElement: a 2 kB icon from this origin; next/image adds nothing here.
    <img alt="" className="rounded-xs" height={18} loading="lazy" src={logo} width={18} />
  );
}

/**
 * Where to get the application: installers served from this installation and
 * store links, side by side.
 *
 * Inside the Telegram Mini App a file is handed to Telegram's browser: the
 * web view drops a download the page starts itself, and an APK in particular
 * has to reach the system's installer.
 */
function Downloads({ client }: { client: Client }) {
  const translate = useTranslations("account");
  const bytes = useBytes();
  const listed = client.downloads ?? [];
  // The catalogue's single download link, unless the list already carries it.
  const store =
    client.downloadUrl && !listed.some((item) => item.url === client.downloadUrl)
      ? client.downloadUrl
      : "";
  if (!store && listed.length === 0) {
    return null;
  }
  return (
    <div className="flex flex-wrap gap-1.5">
      {store && (
        <Button asChild className="h-auto gap-1.5 py-1.5" size="sm" variant="outline">
          <a href={store} rel="noreferrer noopener" target="_blank">
            {translate("connect.download", { app: client.name })}
            <ExternalLink aria-hidden />
          </a>
        </Button>
      )}
      {listed.map((item) =>
        item.kind === "file" ? (
          <Button
            asChild
            className="h-auto gap-1.5 py-1.5"
            key={item.url}
            size="sm"
            variant="outline"
          >
            <a
              download={item.fileName}
              href={item.url}
              onClick={(event) => {
                if (openInTelegramBrowser(item.url)) {
                  event.preventDefault();
                }
              }}
            >
              <Download aria-hidden />
              <span>{item.label}</span>
              <span className="text-[11px] text-muted-foreground">
                {[item.version, item.sizeBytes ? bytes(item.sizeBytes) : ""]
                  .filter(Boolean)
                  .join(" · ")}
              </span>
            </a>
          </Button>
        ) : (
          <Button
            asChild
            className="h-auto gap-1.5 py-1.5"
            key={item.url}
            size="sm"
            variant="outline"
          >
            <a href={item.url} rel="noreferrer noopener" target="_blank">
              {item.label}
              <ExternalLink aria-hidden />
            </a>
          </Button>
        ),
      )}
    </div>
  );
}

/**
 * The link on the operator's mirrors, for a network that blocks the main
 * address. Each is the same credential, so each is shown the same way.
 */
function Mirrors({ mirrors }: { mirrors: { label: string; url: string }[] }) {
  const translate = useTranslations("account");
  const [open, setOpen] = useState(false);
  // Most customers never need a mirror, and a second and third copy of the
  // link under the steps read as more things to do.
  if (!open) {
    return (
      <button
        className="px-1 font-medium text-[13px] text-accent-foreground underline-offset-2 hover:underline"
        onClick={() => setOpen(true)}
        type="button"
      >
        {translate("connect.mirrorsOpen")}
      </button>
    );
  }
  return (
    <div className="space-y-2">
      <p className="px-1 text-[12.5px] text-muted-foreground">{translate("connect.mirrorsHint")}</p>
      {mirrors.map((mirror) => (
        <CopyLink key={mirror.url} label={mirror.label} value={mirror.url} />
      ))}
    </div>
  );
}

/** The manual fallback: the link, truncated, with a copy button. */
function CopyLink({
  label,
  onCopied,
  value,
}: {
  label?: string;
  onCopied?: () => void;
  value: string;
}) {
  const translate = useTranslations("account");
  const [copied, setCopied] = useState(false);

  async function copy() {
    try {
      await navigator.clipboard.writeText(value);
      setCopied(true);
      onCopied?.();
      setTimeout(() => setCopied(false), 1700);
    } catch {
      // A browser that refuses clipboard access is a real case, and silently
      // doing nothing would look like a broken button.
      toast.error(translate("connect.copyFailed"));
    }
  }

  return (
    <div className="flex items-center gap-2 rounded-lg bg-well px-3 py-1.5">
      <p className="min-w-0 flex-1 truncate font-mono text-[11px] text-subtle-foreground">
        <span className="sr-only">{label ?? translate("connect.link")}: </span>
        {label ? `${label} · ` : ""}
        {value}
      </p>
      <Button className="shrink-0 gap-1.5" onClick={copy} size="sm" variant="ghost">
        {copied ? <Check aria-hidden /> : <Copy aria-hidden />}
        {copied ? translate("connect.copied") : translate("connect.copy")}
      </Button>
    </div>
  );
}
