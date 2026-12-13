"use client";

import { Button } from "@omniflow/ui/button";
import { cn } from "@omniflow/ui/lib/utils";
import { toast } from "@omniflow/ui/toast";
import { Check, Copy, Share2 } from "lucide-react";
import { useTranslations } from "next-intl";
import { useState } from "react";

import type { ReferralLinkReason } from "@/components/account/account/types";
import { useMiniApp } from "@/components/account/miniapp";
import { QrCode } from "@/components/qr-code";
import { appLinkWith } from "@/lib/start-param";
import { shareThroughTelegram } from "@/lib/tma";

/**
 * Sending the invite link: the two actions and what just happened.
 *
 * Shared by the invite card and the rewards overview, so the link leaves both
 * the same way and says the same thing afterwards.
 */
export function useShare({
  code,
  link,
  shareText,
  shareTitle,
}: {
  code: string;
  link: string;
  shareText: string;
  shareTitle: string;
}): { copy: () => Promise<void>; share: () => Promise<void>; shared: "copied" | "sent" | null } {
  const translate = useTranslations("account.account");
  const { appLink } = useMiniApp();
  const [shared, setShared] = useState<"copied" | "sent" | null>(null);

  function confirm(outcome: "copied" | "sent") {
    setShared(outcome);
    toast.success(translate(outcome === "sent" ? "referrals.shared" : "referrals.copied"));
    // The button reverts to its resting label so a second share is obviously
    // possible; the live region below has already announced the outcome.
    setTimeout(() => setShared(null), 1800);
  }

  /**
   * Share where the platform has a share sheet, copy where it does not.
   *
   * The share sheet is preferred because a referral link is sent to a person,
   * and on a phone that is one tap into the messenger the friend already uses
   * rather than a copy the customer then has to paste somewhere. A dismissed
   * sheet is not a failure — the customer changed their mind — so an AbortError
   * leaves the screen exactly as it was rather than reporting an error.
   *
   * Inside Telegram its own chat picker comes first: many of its web views have
   * no share sheet at all. The friend is in Telegram too, so the link opens the
   * panel there, already signed in, when the bot has a main Mini App. Telegram
   * does not say whether anything was sent, so nothing is confirmed.
   */
  async function share() {
    if (shareThroughTelegram(appLinkWith(appLink, "ref", code) ?? link, shareText)) {
      return;
    }
    if (typeof navigator !== "undefined" && typeof navigator.share === "function") {
      try {
        await navigator.share({ text: shareText, title: shareTitle, url: link });
        confirm("sent");
        return;
      } catch (shareError) {
        if ((shareError as DOMException)?.name === "AbortError") {
          return;
        }
        // Anything else — a browser that advertises the API but refuses it in
        // this context — falls through to the clipboard rather than dead-ending.
      }
    }
    await copy();
  }

  async function copy() {
    try {
      await navigator.clipboard.writeText(link);
      confirm("copied");
    } catch {
      toast.error(translate("referrals.copyFailed"));
    }
  }

  return { copy, share, shared };
}

/**
 * Everything a customer needs to invite somebody, in one card: what the friend
 * and the customer get, the code, the link with its share controls, and the
 * link as a QR code.
 *
 * It is the whole of the invite screen above the fold, so it says the offer in
 * one sentence and leaves the rules — when a reward is granted, where it is
 * paid, whether it can be withdrawn — to the section underneath.
 *
 * The code is the headline rather than the link because the code is the thing
 * that always exists: an installation with no public URL configured still mints
 * one, and a friend can type it in even when nothing can be shared from here.
 * The link, its controls, and the QR appear only when the server said a link
 * could be built.
 */
export function ShareLink({
  code,
  link,
  linkAvailable,
  linkReason,
  offer,
  shareText,
  shareTitle,
}: {
  code: string;
  link: string;
  linkAvailable: boolean;
  linkReason?: ReferralLinkReason;
  /** The offer in one sentence; empty when neither side is rewarded. */
  offer: string;
  shareText: string;
  shareTitle: string;
}) {
  const translate = useTranslations("account.account");
  const { copy, share, shared } = useShare({ code, link, shareText, shareTitle });

  return (
    <section className="space-y-4 rounded-xl border border-border bg-card p-4">
      {offer && <p className="font-medium text-[14.5px] leading-snug">{offer}</p>}

      <div className="flex items-center gap-4">
        <div className="min-w-0 flex-1">
          <h2 className="text-[12.5px] text-muted-foreground">{translate("referrals.code")}</h2>
          <p
            className="mt-1 select-all break-all font-bold font-mono text-[22px] tracking-[0.08em]"
            data-numeric
          >
            {code}
          </p>
        </div>
        {/* Beside the code rather than under it, so the QR costs no height:
            the card is the whole fold on a phone. 112px still scans from
            another phone's camera held at reading distance. */}
        {linkAvailable && link && (
          <QrCode
            alt={translate("referrals.qr")}
            className="size-28 shrink-0 rounded-lg"
            size={320}
            value={link}
          />
        )}
      </div>

      {linkAvailable ? (
        <>
          <p
            className={cn(
              "truncate rounded-md bg-background px-3 py-2.5 font-mono text-[11px]",
              "text-subtle-foreground",
            )}
          >
            {link}
          </p>
          <div className="flex gap-2">
            <Button className="flex-1" onClick={share} size="lg">
              {shared === "sent" ? <Check aria-hidden /> : <Share2 aria-hidden />}
              {translate("referrals.share")}
            </Button>
            <Button
              aria-label={translate("referrals.copy")}
              onClick={copy}
              size="lg"
              variant="outline"
            >
              {shared === "copied" ? <Check aria-hidden /> : <Copy aria-hidden />}
            </Button>
          </div>
        </>
      ) : (
        // No link, and the reason said out loud. Rendering a disabled share
        // button with no explanation would read as a bug in the panel rather
        // than as a setting nobody has filled in yet.
        <p className="rounded-md border border-border border-dashed px-3 py-2.5 text-[12.5px] text-muted-foreground leading-relaxed">
          {translate(`referrals.linkReason.${linkReason ?? "public_url_not_configured"}`)}
        </p>
      )}

      {/* The confirmation a screen reader hears. The icon swap is the sighted
          equivalent, and neither is the only signal. */}
      <p aria-live="polite" className="sr-only" role="status">
        {shared === "sent" && translate("referrals.shared")}
        {shared === "copied" && translate("referrals.copied")}
      </p>
    </section>
  );
}
