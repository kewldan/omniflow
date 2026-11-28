"use client";

import { cn } from "@omniflow/ui/lib/utils";
import { toast } from "@omniflow/ui/toast";
import { Download, FileText, ImageIcon, Mic, Music, Send } from "lucide-react";
import { useFormatter, useNow, useTranslations } from "next-intl";
import { useState } from "react";
import { useSupportProblem } from "@/components/account/problems";

import { downloadThroughApi } from "@/lib/download";
import { useBytes } from "@/lib/format";
import type { SupportAttachment, SupportMessage } from "./types";

/**
 * The turns of one conversation, as a chat.
 *
 * Three things carry who said what, because any one of them alone fails
 * somebody: the alignment and tint are for a glance, the author's name is
 * written out for a reader who cannot see either, and the list is an ordered one
 * so the sequence survives being read out of order. A chat rendered only as
 * coloured bubbles is a chat that is unusable with a screen reader — so the
 * customer's own name is still in every turn of theirs, only not on screen,
 * where the right-hand side already says it.
 *
 * Turns are grouped the way a messenger groups them: a day is named once, and
 * a run of replies from the desk is signed once. Each turn used to be a card
 * with its own heading and a relative time, and four short lines filled a
 * phone.
 *
 * A system turn is neither side's: it is a full-width note about something that
 * happened to the conversation, so it is centred and quiet rather than dressed as
 * a message from a person.
 */
export function ConversationTurns({
  firstUnreadId,
  messages,
}: {
  /**
   * The oldest message that was still unread when this screen opened. It draws a
   * divider and nothing else — read state itself belongs to the server, which is
   * told the conversation was opened and decides what counts as read from there.
   */
  firstUnreadId: number | null;
  messages: SupportMessage[];
}) {
  const translate = useTranslations("account.support");
  const format = useFormatter();
  const now = useNow();
  // Days are compared as the customer's calendar prints them, so a turn sent at
  // five to midnight is yesterday's in their time zone and not in the server's.
  const dayOf = (value: Date) =>
    format.dateTime(value, { day: "numeric", month: "long", year: "numeric" });
  const today = dayOf(now);
  const yesterday = dayOf(new Date(now.getTime() - 86_400_000));

  return (
    <ol aria-label={translate("ticket.conversation")} className="flex flex-col">
      {messages.map((message, index) => {
        const sent = new Date(message.createdAt);
        const day = dayOf(sent);
        const previous = messages[index - 1];
        const newDay = !previous || dayOf(new Date(previous.createdAt)) !== day;
        const unread = firstUnreadId === message.id;
        // The first of a run: after a day's name, the divider, or the other side.
        const opens = newDay || unread || previous?.author !== message.author;
        return (
          <li className={opens ? "pt-3" : "pt-1"} key={message.id}>
            {newDay && (
              <p className="pb-3 text-center text-[12px] text-subtle-foreground">
                {day === today
                  ? translate("ticket.today")
                  : day === yesterday
                    ? translate("ticket.yesterday")
                    : format.dateTime(sent, { day: "numeric", month: "long" })}
              </p>
            )}
            {/* The rules either side are decoration and are hidden; the sentence
                between them is real content and is read out in sequence, which is
                what tells a screen-reader user where the new turns begin. */}
            {unread && (
              <p
                className="flex items-center gap-3 pb-3 font-semibold text-[13px] text-accent-foreground"
                id={NEW_TURNS_ID}
              >
                <span aria-hidden className="h-px flex-1 bg-primary/40" />
                {translate("ticket.newDivider")}
                <span aria-hidden className="h-px flex-1 bg-primary/40" />
              </p>
            )}
            <ConversationTurn
              message={message}
              signed={opens}
              time={format.dateTime(sent, { hour: "2-digit", minute: "2-digit" })}
            />
          </li>
        );
      })}
    </ol>
  );
}

/** Where the unread turns begin, for the screen to scroll to on opening. */
export const NEW_TURNS_ID = "support-new-turns";

function ConversationTurn({
  message,
  signed,
  time,
}: {
  message: SupportMessage;
  /** The first turn of its run, which carries the desk's name on screen. */
  signed: boolean;
  time: string;
}) {
  const translate = useTranslations("account.support");
  const mine = message.author === "customer";
  const system = message.author === "system";

  if (system) {
    return (
      <p className="px-6 py-1 text-center text-[12.5px] text-subtle-foreground leading-relaxed">
        {message.body}
      </p>
    );
  }

  return (
    <article
      className={cn(
        "w-fit max-w-[85%] space-y-2 rounded-xl border px-3.5 py-2.5",
        mine ? "ml-auto border-primary/25 bg-primary/10" : "border-border bg-card",
      )}
    >
      <header
        className={cn(
          mine || !signed ? "sr-only" : "font-semibold text-[12.5px] text-muted-foreground",
        )}
      >
        {translate(`author.${message.author}`)}
      </header>
      {/* The body is plain text written by a person and is rendered as such.
          `whitespace-pre-wrap` keeps their line breaks; nothing is interpreted as
          markup, which is what keeps an operator's reply from ever becoming one. */}
      {message.body && (
        <p className="whitespace-pre-wrap text-[14px] leading-relaxed">{message.body}</p>
      )}
      {message.attachments.length > 0 && (
        <ul className="space-y-1.5">
          {message.attachments.map((attachment) => (
            <li key={attachment.id}>
              <AttachmentRow attachment={attachment} />
            </li>
          ))}
        </ul>
      )}
      <time
        className="block text-right text-[11.5px] text-muted-foreground"
        dateTime={message.createdAt}
      >
        {time}
      </time>
    </article>
  );
}

/**
 * One attached file.
 *
 * A file that arrived through Telegram is shown as what it is and given no
 * download control at all. Omniflow holds the reference, not the bytes, so a
 * button here could only ever fail — and a control that cannot work is worse
 * than its absence, because it also costs the customer a click to find out.
 */
function AttachmentRow({ attachment }: { attachment: SupportAttachment }) {
  const translate = useTranslations("account.support");
  const describeProblem = useSupportProblem();
  const formatBytes = useBytes();
  const [busy, setBusy] = useState(false);
  const Icon =
    attachment.kind === "photo"
      ? ImageIcon
      : attachment.kind === "voice"
        ? Mic
        : attachment.kind === "audio"
          ? Music
          : FileText;
  const name =
    attachment.kind === "voice"
      ? translate("attachments.voice")
      : attachment.fileName || translate("attachments.unnamed");

  if (!attachment.downloadable) {
    return (
      <div className="flex items-start gap-2 rounded-md border border-border border-dashed px-2.5 py-2">
        <Send aria-hidden className="mt-0.5 size-[13px] shrink-0 text-subtle-foreground" />
        <div className="min-w-0">
          <p className="truncate font-medium text-[12.5px]">{name}</p>
          <p className="mt-0.5 text-[11.5px] text-muted-foreground leading-relaxed">
            <span className="text-subtle-foreground">{translate("attachments.remote")}</span>
            {" — "}
            {translate("attachments.remoteDescription")}
          </p>
        </div>
      </div>
    );
  }

  // A button rather than a link: the file is fetched through the API so a
  // refusal — the file was purged, storage is down — is shown as a message
  // instead of being saved to disk as a problem document named like the file.
  return (
    <button
      className="flex w-full items-center gap-2 rounded-md border border-border px-2.5 py-2 text-left transition-colors hover:bg-accent focus-visible:outline-2 focus-visible:outline-ring focus-visible:outline-offset-2 disabled:opacity-60"
      disabled={busy}
      onClick={async () => {
        setBusy(true);
        try {
          await downloadThroughApi(
            `/v1/account/support/attachments/${encodeURIComponent(attachment.id)}`,
            name,
          );
        } catch (downloadError) {
          toast.error(describeProblem(downloadError));
        } finally {
          setBusy(false);
        }
      }}
      type="button"
    >
      <Icon aria-hidden className="size-[13px] shrink-0 text-muted-foreground" />
      <span className="min-w-0 flex-1 truncate font-medium text-[12.5px]">{name}</span>
      <span className="shrink-0 text-[12px] text-subtle-foreground">
        {formatBytes(attachment.sizeBytes)}
      </span>
      <Download aria-hidden className="size-[13px] shrink-0 text-subtle-foreground" />
      <span className="sr-only">
        {busy ? translate("attachments.downloading") : translate("attachments.download")}
      </span>
    </button>
  );
}
