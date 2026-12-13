"use client";

import { Button } from "@omniflow/ui/button";
import { Label } from "@omniflow/ui/label";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@omniflow/ui/select";
import { toast } from "@omniflow/ui/toast";
import {
  BellRing,
  Check,
  Copy,
  FileText,
  LogOut,
  MonitorSmartphone,
  Moon,
  Route,
  Shield,
  ShieldCheck,
  Sun,
} from "lucide-react";
import { useRouter } from "next/navigation";
import { useLocale, useTranslations } from "next-intl";
import { useTheme } from "next-themes";
import { useState } from "react";
import useSWR from "swr";
import { HubNav, type HubNavItem } from "@/components/account/account/hub-nav";
import { HomeScreenRow } from "@/components/account/home-screen-row";
import { useNavFacts } from "@/components/account/nav-facts";
import { SectionLabel } from "@/components/account/state";
import { NEWS_KEY } from "@/components/account/support/types";
import { useSwitchLocale } from "@/components/intl/locale-switch";
import { useAllowedThemes } from "@/components/theme-provider";
import { type AccountNavEntry, DEVICES_ENTRY, GROUPS, NEWS_ENTRY } from "@/lib/account-navigation";
import { useAccount } from "@/lib/account-session";
import { type ApiError, apiFetch, fetcher } from "@/lib/api";
import { useMoney } from "@/lib/format";
import { isLocale, LOCALES, type Locale } from "@/lib/locale";
import { useSmartEnabled } from "@/lib/smart-enabled";

/** The parts of other screens' reads the menu prints beside its rows. */
type Overview = {
  subscriptions: { devices: { used: number; limit?: number | null; unlimited: boolean } }[];
};
type Wallet = { balances: { currency: string; availableMinor: number }[]; currency: string };

/**
 * The profile tab: who you are, and the way into everything that is not a tab.
 *
 * On a phone this is the menu. The bar holds four destinations, and the rest —
 * the wallet, orders, invites, offers, gifts, devices, announcements, settings —
 * is listed here in the same groups the desktop sidebar uses. A row says what
 * its destination holds where that is a number worth reading before opening:
 * the balance, the device places taken, offers and announcements waiting.
 *
 * On a desktop the sidebar already lists those groups, so they are hidden here
 * and the page is what its name says: the account and its settings.
 *
 * Theme and language are set here rather than in a header control — they are
 * chosen once, and a persistent toggle in the chrome would spend space on
 * something nobody changes twice.
 */
export default function ProfilePage() {
  const translate = useTranslations("account");
  // A second namespace, not a duplicate: v0.10's copy lives in its own fragment
  // so the screens shipping it can be merged independently of the v0.9 catalogue
  // this page was written against.
  const hub = useTranslations("account.account");
  const { refresh, session } = useAccount();
  const customer = session?.customer;
  const smart = useSmartEnabled();
  const facts = useNavFacts();
  const money = useMoney({ trimZeroFraction: true });

  const quiet = { revalidateOnFocus: false, shouldRetryOnError: false };
  const { data: overview } = useSWR<Overview, ApiError>("/v1/account/overview", fetcher, quiet);
  const { data: wallet } = useSWR<Wallet, ApiError>("/v1/account/wallet?limit=20", fetcher, quiet);
  const { data: offers } = useSWR<{ items?: unknown[] }, ApiError>(
    "/v1/account/offers",
    fetcher,
    quiet,
  );
  const { data: news } = useSWR<{ unreadCount?: number }, ApiError>(NEWS_KEY, fetcher, quiet);

  const balance = wallet?.balances.find((item) => item.currency === wallet.currency);
  // Places are counted per subscription, so with several the row would add up
  // numbers that are not one limit; it says nothing then.
  const places = overview?.subscriptions.length === 1 ? overview.subscriptions[0]?.devices : null;
  const values: Record<string, Partial<HubNavItem>> = {
    devices: {
      value: places
        ? places.unlimited || !places.limit
          ? String(places.used)
          : `${places.used} / ${places.limit}`
        : undefined,
    },
    offers: { badge: offers?.items?.length ?? 0 },
    wallet: { value: balance ? money(balance.availableMinor, balance.currency) : undefined },
  };
  const row = (entry: AccountNavEntry): HubNavItem => ({
    href: entry.href,
    icon: entry.icon,
    label: translate(`nav.${entry.key}`),
    ...values[entry.key],
  });

  return (
    <div className="animate-step-in space-y-5">
      <AccountCard
        id={customer?.id}
        method={translate(`profile.method.${session?.session.authMethod ?? "telegram"}`, {
          provider: session?.session.authProvider ?? "",
        })}
      />

      {/* The menu. The sidebar carries the same groups from `md` up. */}
      <div className="space-y-5 md:hidden">
        {/* Rewards are a tab on a phone, so the menu does not repeat them. */}
        {GROUPS.filter((group) => group.key !== "bonuses").map((group) => (
          <HubGroup
            items={group.items.filter((entry) => entry.key !== "renewal" || facts.renewal).map(row)}
            key={group.key}
            label={translate(`nav.groups.${group.key}`)}
          />
        ))}
        <HubGroup
          items={[
            row(DEVICES_ENTRY),
            ...(smart
              ? [{ href: "/account/servers", icon: Route, label: translate("nav.servers") }]
              : []),
          ]}
          label={translate("nav.groups.connection")}
        />
      </div>

      {/* The address Telegram's own "Settings" opens. */}
      <div className="scroll-mt-4" id="settings">
        <SectionLabel>{translate("nav.groups.settings")}</SectionLabel>
      </div>
      <ThemeChoice />
      <LanguageChoice
        current={customer?.locale ?? "en"}
        onSaved={refresh}
        timezone={customer?.timezone ?? "UTC"}
      />
      {/* Notification preferences and personal data sit together because they
          are the same decision seen from two sides: what may be sent to you, and
          what is held about you. */}
      <HubNav
        items={[
          {
            description: hub("hub.preferencesHint"),
            href: "/account/preferences",
            icon: BellRing,
            label: hub("hub.preferences"),
          },
          {
            description: hub("hub.sessionsHint"),
            href: "/account/security",
            icon: Shield,
            label: translate("profile.sessions"),
          },
          {
            description: hub("hub.privacyHint"),
            href: "/account/privacy",
            icon: ShieldCheck,
            label: hub("hub.privacy"),
          },
        ]}
        label={translate("nav.groups.settings")}
      />
      <HomeScreenRow />

      <HubGroup
        items={[
          { ...row(NEWS_ENTRY), badge: news?.unreadCount ?? 0 },
          {
            // The operator's published documents. They are readable without a
            // session — a payment provider's reviewer opens them too — so this
            // is a way in rather than the only one.
            href: "/pages",
            icon: FileText,
            label: hub("hub.documents"),
          },
        ]}
        label={translate("nav.groups.about")}
      />

      <SignOutButton />
    </div>
  );
}

function HubGroup({ items, label }: { items: HubNavItem[]; label: string }) {
  return (
    <>
      <SectionLabel>{label}</SectionLabel>
      <HubNav items={items} label={label} />
    </>
  );
}

/**
 * Who is signed in, and the reference support will ask for.
 *
 * The identifier is shown by its ends, which are enough to recognise it, and
 * one tap copies all of it — which is how it reaches support. Printed whole it
 * was a wrapped line of hexadecimal nobody reads.
 */
function AccountCard({ id, method }: { id?: string; method: string }) {
  const translate = useTranslations("account");
  const [copied, setCopied] = useState(false);
  const [pictured, setPictured] = useState(true);

  return (
    <section className="flex items-center gap-3 rounded-xl border border-border bg-card p-4">
      {pictured && (
        // biome-ignore lint/performance/noImgElement: a private, same-origin photo the API serves
        <img
          alt=""
          className="size-10 shrink-0 rounded-full object-cover"
          height={40}
          onError={() => setPictured(false)}
          src="/v1/account/avatar"
          width={40}
        />
      )}
      <div className="min-w-0 flex-1">
        <p className="text-[12.5px] text-subtle-foreground">{translate("profile.signedIn")}</p>
        <p className="truncate font-semibold text-[15px]">{method}</p>
      </div>
      {id && (
        <Button
          className="shrink-0 font-mono text-[12px] text-muted-foreground"
          onClick={() => {
            void navigator.clipboard?.writeText(id).then(
              () => {
                setCopied(true);
                window.setTimeout(() => setCopied(false), 2000);
              },
              () => undefined,
            );
          }}
          size="sm"
          title={id}
          variant="outline"
        >
          {copied ? translate("nav.copied") : `ID ${id.slice(0, 4)}…${id.slice(-4)}`}
          {copied ? <Check aria-hidden /> : <Copy aria-hidden />}
          <span className="sr-only">{translate("nav.copyAccountId")}</span>
        </Button>
      )}
    </section>
  );
}

/**
 * Leaving.
 *
 * The panel had no way out that was not "sign out everywhere", two levels down
 * under sessions — which is the wrong default on a shared computer and the wrong
 * place to look for it. Ending this session is one button on the account page;
 * ending all of them stays where it belongs, beside the list of them.
 */
function SignOutButton() {
  const translate = useTranslations("account");
  const router = useRouter();
  const [busy, setBusy] = useState(false);

  return (
    <Button
      className="w-full"
      disabled={busy}
      onClick={async () => {
        setBusy(true);
        try {
          await apiFetch("/v1/account/auth/logout", { method: "POST" });
          router.replace("/account/sign-in");
        } catch {
          toast.error(translate("nav.signOutFailed"));
          setBusy(false);
        }
      }}
      size="lg"
      variant="destructive-outline"
    >
      <LogOut aria-hidden />
      {translate("nav.signOut")}
    </Button>
  );
}

/**
 * The theme toggle.
 *
 * It stays a device preference rather than an account one: the same person
 * reasonably wants dark on a phone at night and light on a laptop, and syncing
 * it across devices would make that impossible.
 */
function ThemeChoice() {
  const translate = useTranslations("account");
  const { setTheme, theme } = useTheme();
  const allowedThemes = useAllowedThemes();

  // An installation offering one mode has nothing to choose here. A pair of
  // buttons where one of them cannot take effect is worse than no buttons.
  const modes = (["dark", "light"] as const).filter((option) => allowedThemes.includes(option));
  if (modes.length < 2) {
    return null;
  }
  // "System" is only offered where both modes are, because following the device
  // means being able to land on either. It is listed last rather than first: a
  // customer who came here came to override something.
  const options = [...modes, "system"] as const;

  // The heading belongs to the control rather than to the page, so an
  // installation with one mode loses both together instead of leaving a
  // section label above nothing.
  return (
    <>
      {/* Three equal columns that never overflow: on the narrowest phone a
          label shortens with an ellipsis instead of pushing the last option
          out of the card. */}
      <fieldset className="@container grid grid-cols-3 gap-1 rounded-full border border-border bg-card p-1">
        <legend className="sr-only">{translate("profile.appearance")}</legend>
        {options.map((option) => (
          <Button
            aria-pressed={theme === option}
            className="min-w-0 gap-1.5 rounded-full px-2 @max-[18rem]:px-1 @max-[22rem]:[&>svg]:hidden"
            key={option}
            onClick={() => setTheme(option)}
            size="sm"
            variant={theme === option ? "secondary" : "ghost"}
          >
            {option === "dark" ? (
              <Moon aria-hidden />
            ) : option === "light" ? (
              <Sun aria-hidden />
            ) : (
              <MonitorSmartphone aria-hidden />
            )}
            <span className="truncate">{translate(`profile.theme.${option}`)}</span>
          </Button>
        ))}
      </fieldset>
    </>
  );
}

/**
 * The language choice.
 *
 * Unlike the theme this is stored on the account, because it also decides the
 * language of the messages the bot sends — a preference that has to survive the
 * browser it was set in.
 */
function LanguageChoice({
  current,
  onSaved,
  timezone,
}: {
  current: string;
  onSaved: () => void;
  timezone: string;
}) {
  const translate = useTranslations("account");
  const locale = useLocale();
  const translateLanguage = useTranslations("common.language");
  const switchLocale = useSwitchLocale();
  const [busy, setBusy] = useState(false);
  // Only the languages the operator offers; the current one stays listed so
  // the field never shows an empty value.
  const { data: offered } = useSWR<{ languages: string[] }, ApiError>(
    "/v1/account/languages",
    fetcher,
    {
      shouldRetryOnError: false,
    },
  );
  const choices = LOCALES.filter(
    (code) => code === current || (offered?.languages ?? ["ru", "en"]).includes(code),
  );

  async function save(next: string) {
    if (next === current) {
      return;
    }
    setBusy(true);
    try {
      await apiFetch("/v1/account/me", {
        body: JSON.stringify({ locale: next, timezone }),
        method: "PATCH",
      });
      onSaved();
      // The page is rendered from the language cookie, so writing it and
      // refreshing is what shows the catalogue just chosen.
      switchLocale(next as Locale);
      toast.success(translate("profile.languageSaved"));
    } catch (saveError) {
      toast.error((saveError as ApiError).message);
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="space-y-2 rounded-xl border border-border bg-card p-4">
      <Label htmlFor="account-locale">{translate("profile.language")}</Label>
      <Select defaultValue={current} disabled={busy} onValueChange={save}>
        <SelectTrigger id="account-locale">
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          {choices.map((code) => (
            <SelectItem key={code} lang={code} value={code}>
              {translateLanguage(code)}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
      <p className="text-[12.5px] text-subtle-foreground">
        {translate("profile.languageHint", {
          current: translateLanguage(isLocale(locale) ? locale : "en"),
        })}
      </p>
    </div>
  );
}
