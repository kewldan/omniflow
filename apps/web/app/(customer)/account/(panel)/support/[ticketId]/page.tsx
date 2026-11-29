"use client";

import { Button, buttonVariants } from "@omniflow/ui/button";
import { ConfirmDialog } from "@omniflow/ui/confirm-dialog";
import { Label } from "@omniflow/ui/label";
import { cn } from "@omniflow/ui/lib/utils";
import { toast } from "@omniflow/ui/toast";
import { ArrowRight, ArrowUp, FileText, ImageIcon, Paperclip, Star, X } from "lucide-react";
import Link from "next/link";
import { useParams } from "next/navigation";
import { useTranslations } from "next-intl";
import { type FormEvent, useEffect, useId, useRef, useState } from "react";
import useSWR, { useSWRConfig } from "swr";
import { useSupportProblem } from "@/components/account/problems";
import { AccountNotice, ListSkeleton } from "@/components/account/state";
import { ConversationTurns, NEW_TURNS_ID } from "@/components/account/support/conversation";
import { TicketStatusBadge } from "@/components/account/support/ticket-row";
import {
  SUPPORT_LIMITS_KEY,
  type SupportConversation,
  type SupportLimits,
} from "@/components/account/support/types";
import { rejectAttachment, uploadSupportAttachment } from "@/components/account/support/upload";
import { type ApiError, apiFetch, fetcher } from "@/lib/api";
import { useBytes } from "@/lib/format";
import { useContentKey } from "@/lib/idempotency";
import { describeMediaType, describeMediaTypes } from "@/lib/media-types";

/** Every cached page of the ticket list, so a change here is reflected there. */
function isTicketListKey(key: unknown): boolean {
  return typeof key === "string" && key.startsWith("/v1/account/support/tickets?");
}

/**
 * One conversation.
 *
 * The screen's job beyond showing the thread is to make the state of the
 * conversation legible before the customer types: a closed ticket offers a
 * reopen rather than a composer that would be refused, and a merged one points at
 * where its answer will actually arrive rather than showing a thread that has
 * stopped moving for reasons nothing on the page explains.
 */
export default function SupportTicketPage() {
  const translate = useTranslations("account.support");
  const describeProblem = useSupportProblem();
  const { ticketId } = useParams<{ ticketId: string }>();
  const { mutate: mutateGlobal } = useSWRConfig();
  const conversationKey = `/v1/account/support/tickets/${ticketId}`;
  // The thread polls while it is still alive, so an operator's reply or a
  // system notice appears without a reload; a closed or merged conversation is
  // finished and is read once. Fifteen seconds matches the desk's own refresh.
  const { data, error, isLoading, mutate } = useSWR<SupportConversation, ApiError>(
    conversationKey,
    fetcher,
    {
      refreshInterval: (latest) =>
        latest && (latest.ticket.status === "closed" || latest.ticket.status === "merged")
          ? 0
          : 15_000,
    },
  );
  const { data: limits } = useSWR<SupportLimits, ApiError>(SUPPORT_LIMITS_KEY, fetcher);

  const [busy, setBusy] = useState(false);
  const [confirmClose, setConfirmClose] = useState(false);
  const [divider, setDivider] = useState<number | null>(null);
  const opened = useRef<string | null>(null);

  /**
   * Opening the conversation marks it read — on the server, for every surface.
   *
   * Read state is a property of the message rather than of this screen, which is
   * why nothing here keeps its own idea of what has been seen: the same reply
   * read in Telegram arrives here already read, and this call is what makes the
   * reverse true. The divider is the one thing derived locally, and it is only a
   * record of what the server said was unread at the moment the page opened.
   */
  useEffect(() => {
    if (!data || opened.current === ticketId) {
      return;
    }
    opened.current = ticketId;
    const oldestUnread = data.messages.find((message) => message.unread);
    setDivider(oldestUnread?.id ?? null);
    if (data.ticket.unreadCount === 0) {
      return;
    }
    apiFetch(`${conversationKey}/read`, { method: "POST" })
      .then(() => mutateGlobal(isTicketListKey))
      // A failed read is not worth a toast. The customer came to read the reply,
      // they have it, and the badge will clear on the next successful open.
      .catch(() => undefined);
  }, [conversationKey, data, mutateGlobal, ticketId]);

  // A conversation opens where the customer left off: at the first turn they
  // have not read, or at the latest one, the way a messenger does. The page
  // used to open at the top, a scroll away from both.
  const end = useRef<HTMLDivElement>(null);
  const placed = useRef(false);
  useEffect(() => {
    if (!data || placed.current || opened.current !== ticketId) {
      return;
    }
    placed.current = true;
    requestAnimationFrame(() => {
      const unread = document.getElementById(NEW_TURNS_ID);
      if (unread) {
        unread.scrollIntoView({ block: "center" });
      } else {
        end.current?.scrollIntoView({ block: "end" });
      }
    });
  }, [data, ticketId]);

  async function runTicketAction(action: "close" | "reopen") {
    setBusy(true);
    try {
      await apiFetch(`${conversationKey}/${action}`, { method: "POST" });
      await mutate();
      await mutateGlobal(isTicketListKey);
      toast.success(translate(action === "close" ? "ticket.closed" : "ticket.reopened"));
    } catch (actionError) {
      toast.error(describeProblem(actionError));
    } finally {
      setBusy(false);
      setConfirmClose(false);
    }
  }

  if (isLoading) {
    return <ListSkeleton rows={3} />;
  }
  if (error || !data) {
    const missing = error?.status === 404;
    return (
      <AccountNotice
        action={
          missing ? (
            <Button asChild>
              <Link href="/account/support">{translate("tickets.title")}</Link>
            </Button>
          ) : (
            <Button onClick={() => mutate()}>{translate("actions.retry")}</Button>
          )
        }
        description={
          missing ? translate("problem.not_found") : translate("ticket.errorDescription")
        }
        title={translate("ticket.error")}
        variant={error?.status === 503 ? "offline" : "danger"}
      />
    );
  }

  const { messages, ticket } = data;

  return (
    <div className="animate-step-in space-y-4">
      <header className="space-y-2">
        <h1 className="font-semibold text-[18px] leading-snug tracking-[-0.02em]">
          {ticket.subject}
        </h1>
        <div className="flex items-center gap-2">
          <TicketStatusBadge status={ticket.status} />
          {/* No "created on": the thread's first day says when it began. */}
          <span className="flex-1" />
          {/* Up here, beside the state it changes: under the reply box it was a
              red button the size of Send, one thumb's slip below it. */}
          {ticket.open && (
            <Button
              className="shrink-0 text-muted-foreground"
              disabled={busy}
              onClick={() => setConfirmClose(true)}
              size="sm"
              variant="ghost"
            >
              {translate("ticket.close")}
            </Button>
          )}
        </div>
      </header>

      {ticket.mergedIntoTicketId && (
        <div
          className="space-y-2 rounded-lg border border-info/40 bg-info/10 px-4 py-3"
          role="status"
        >
          <p className="font-semibold text-[13.5px]">{translate("ticket.merged")}</p>
          <p className="text-[12.5px] leading-relaxed">{translate("ticket.mergedDescription")}</p>
          <Button asChild size="sm" variant="outline">
            <Link href={`/account/support/${ticket.mergedIntoTicketId}`}>
              {translate("ticket.mergedLink")}
              <ArrowRight aria-hidden />
            </Link>
          </Button>
        </div>
      )}

      {messages.length === 0 ? (
        <AccountNotice
          description={translate("ticket.emptyDescription")}
          title={translate("ticket.empty")}
        />
      ) : (
        <ConversationTurns firstUnreadId={divider} messages={messages} />
      )}

      {ticket.status === "resolved" && ticket.canReply && (
        <p className="rounded-lg border border-border bg-card px-4 py-3 text-[12.5px] text-muted-foreground leading-relaxed">
          {translate("ticket.resolvedHint")}
        </p>
      )}

      <RatingCard
        canRate={ticket.canRate}
        conversationKey={conversationKey}
        onRated={async () => {
          await mutate();
          await mutateGlobal(isTicketListKey);
        }}
        rating={ticket.rating}
      />

      {ticket.canReply ? (
        <Composer
          conversationKey={conversationKey}
          limits={limits}
          onSent={async () => {
            // Somebody who has answered has read what they answered: the
            // "new since you opened" line above their own reply is stale.
            setDivider(null);
            // A reply or an upload moves the ticket in the list as well.
            await mutate();
            await mutateGlobal(isTicketListKey);
            // After the new turn has been laid out, not before.
            requestAnimationFrame(() =>
              end.current?.scrollIntoView({ behavior: "smooth", block: "end" }),
            );
          }}
          ticketId={ticketId}
        />
      ) : (
        !ticket.mergedIntoTicketId && (
          <div className="space-y-3 rounded-lg border border-border bg-card px-4 py-3.5">
            <p className="font-semibold text-[13.5px]">{translate("ticket.cannotReply")}</p>
            <p className="text-[12.5px] text-muted-foreground leading-relaxed">
              {translate("ticket.cannotReplyDescription")}
            </p>
            <Button disabled={busy} onClick={() => runTicketAction("reopen")} size="sm">
              {translate("ticket.reopen")}
            </Button>
          </div>
        )
      )}
      {/* The end of the thread, for scrolling to. Its margin is the composer's
          own offset from the bottom: without it the newest turn stops under the
          composer instead of above it. */}
      <div aria-hidden ref={end} style={{ scrollMarginBottom: 104 }} />

      <ConfirmDialog
        cancelLabel={translate("actions.cancel")}
        confirmLabel={translate("ticket.close")}
        description={translate("ticket.closeConfirmDescription")}
        destructive
        onConfirm={() => runTicketAction("close")}
        onOpenChange={setConfirmClose}
        open={confirmClose}
        pending={busy}
        title={translate("ticket.closeConfirm")}
      />
    </div>
  );
}

/**
 * The message box, pinned above the tab bar the way a messenger pins it.
 *
 * One box sends both things a customer sends: text, or a file with text beside
 * it. They used to be two forms under the thread — a reply with its own label
 * and full-width button, then a second form that grew a note field and a second
 * send button once a file was chosen — and the box sat at the end of the page,
 * a scroll past every turn.
 *
 * The limits are applied in the browser the moment a file is picked — the
 * server checks them again, because nothing in a browser is a boundary — and a
 * refusal names this file's size or type and the installation's rule, before a
 * slow connection spends a minute on it.
 */
function Composer({
  conversationKey,
  limits,
  onSent,
  ticketId,
}: {
  conversationKey: string;
  /** Absent until the limits have loaded; attaching waits for them. */
  limits?: SupportLimits;
  onSent: () => Promise<unknown>;
  ticketId: string;
}) {
  const translate = useTranslations("account.support");
  const describeProblem = useSupportProblem();
  const formatBytes = useBytes();
  const idempotencyKey = useContentKey();
  const fieldId = useId();
  const fileId = useId();
  const [message, setMessage] = useState("");
  // The picker is remounted rather than reset through a ref: a file input only
  // fires `change` when the value actually differs — so a customer who shrinks
  // a rejected file and picks the same name again would otherwise get no event.
  const [pickerKey, setPickerKey] = useState(0);
  const [file, setFile] = useState<File | null>(null);
  const [rejection, setRejection] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const field = useRef<HTMLTextAreaElement>(null);

  /** As tall as what is typed, up to a few lines; then it scrolls. */
  function fit(element: HTMLTextAreaElement) {
    element.style.height = "auto";
    element.style.height = `${Math.min(element.scrollHeight, 132)}px`;
  }

  function chooseFile(chosen: File | null) {
    setRejection(null);
    if (!chosen || !limits) {
      setFile(null);
      return;
    }
    const refusal = rejectAttachment(chosen, limits);
    if (refusal) {
      setFile(null);
      setPickerKey((generation) => generation + 1);
      setRejection(
        refusal.reason === "too_large"
          ? translate("attachments.tooLargeLocal", {
              limit: formatBytes(limits.maxAttachmentBytes),
              size: formatBytes(chosen.size),
            })
          : translate("attachments.mediaTypeLocal", {
              type: describeMediaType(chosen.type || chosen.name.split(".").pop() || ""),
              types: describeMediaTypes(limits.allowedMediaTypes),
            }),
      );
      return;
    }
    setFile(chosen);
  }

  async function submit(event?: FormEvent) {
    event?.preventDefault();
    const body = message.trim();
    if (busy || (!body && !file)) {
      return;
    }
    setBusy(true);
    try {
      if (file) {
        // The key is derived from the file and the text, so a double-tapped
        // Send reaches the message that already exists, while a different file
        // or a rewritten line is a new upload.
        await uploadSupportAttachment(
          ticketId,
          file,
          body,
          idempotencyKey(`${file.name}|${file.size}|${file.lastModified}|${body}`),
        );
      } else {
        await apiFetch(`${conversationKey}/messages`, {
          body: JSON.stringify({ message: body }),
          headers: { "Idempotency-Key": idempotencyKey(body) },
          method: "POST",
        });
      }
      setMessage("");
      setFile(null);
      setPickerKey((generation) => generation + 1);
      if (field.current) {
        field.current.style.height = "";
      }
      // The turn appearing in the thread is the confirmation; a toast on top
      // of every line sent was a messenger that congratulates you for typing.
      await onSent();
    } catch (sendError) {
      toast.error(describeProblem(sendError));
    } finally {
      setBusy(false);
    }
  }

  return (
    <form
      className="sticky bottom-[88px] z-20 space-y-2 rounded-xl border border-border bg-card/95 p-2 shadow-lg backdrop-blur has-[textarea:focus-visible]:border-primary md:bottom-4"
      onSubmit={submit}
    >
      {rejection && (
        <p
          className="px-1 text-[12px] text-destructive leading-relaxed"
          id={`${fileId}-error`}
          role="alert"
        >
          {rejection}
        </p>
      )}
      {file && (
        <p className="flex items-center gap-2 px-1 text-[12.5px]">
          {/* Drawn as it will appear in the thread, so it reads as "this goes
              with the message", not as a second attach control. A long name
              gives way; the size does not. */}
          {file.type.startsWith("image/") ? (
            <ImageIcon aria-hidden className="size-4 shrink-0 text-muted-foreground" />
          ) : (
            <FileText aria-hidden className="size-4 shrink-0 text-muted-foreground" />
          )}
          <span className="min-w-0 flex-1 truncate font-medium">{file.name}</span>
          <span className="shrink-0 text-muted-foreground">{formatBytes(file.size)}</span>
          <Button
            aria-label={translate("attachments.remove")}
            disabled={busy}
            onClick={() => {
              setFile(null);
              setPickerKey((generation) => generation + 1);
            }}
            size="icon-sm"
            type="button"
            variant="ghost"
          >
            <X aria-hidden />
          </Button>
        </p>
      )}
      {/* The count shows up only when the end is near: a chat line is rarely
          four thousand characters, and a counter under every "thanks" is noise.
          `maxLength` stops the typing; this says why. */}
      {limits && limits.maxMessageLength - message.length <= COUNT_FROM && (
        <p aria-live="polite" className="px-1 text-[12px] text-subtle-foreground">
          {translate("new.remaining", {
            count: Math.max(0, limits.maxMessageLength - message.length),
          })}
        </p>
      )}
      <div className="flex items-end gap-1.5">
        {limits && (
          <>
            {/* The native control stays — it is what opens the system picker and
                what assistive technology announces — hidden behind a label
                drawn as a button, because the browser draws its own button and
                "No file chosen" in the browser's language. */}
            <input
              accept={limits.allowedMediaTypes.join(",")}
              aria-describedby={rejection ? `${fileId}-error` : undefined}
              aria-invalid={rejection ? true : undefined}
              className="peer sr-only"
              disabled={busy}
              id={fileId}
              key={pickerKey}
              onChange={(event) => chooseFile(event.target.files?.[0] ?? null)}
              type="file"
            />
            <Label
              className={cn(
                buttonVariants({ size: "icon", variant: "ghost" }),
                "shrink-0 cursor-pointer peer-focus-visible:ring-[3px] peer-focus-visible:ring-ring/40 peer-disabled:cursor-not-allowed peer-disabled:opacity-50",
              )}
              htmlFor={fileId}
              title={translate("attachments.title")}
            >
              <Paperclip aria-hidden />
              <span className="sr-only">{translate("attachments.title")}</span>
            </Label>
          </>
        )}
        <Label className="sr-only" htmlFor={fieldId}>
          {translate("ticket.reply")}
        </Label>
        {/* A bare field: the box around the whole composer is its frame, and
            the shared one would draw a second box and a second focus ring
            inside it. */}
        <textarea
          className="min-h-9 w-full flex-1 bg-transparent px-2 py-2 text-sm placeholder:text-subtle-foreground focus-visible:outline-none disabled:opacity-50"
          disabled={busy}
          id={fieldId}
          maxLength={limits?.maxMessageLength}
          onChange={(event) => {
            setMessage(event.target.value);
            fit(event.target);
          }}
          onKeyDown={(event) => {
            // Enter is a new line, as it is on a phone; with the modifier it sends.
            if (event.key === "Enter" && (event.metaKey || event.ctrlKey)) {
              void submit();
            }
          }}
          placeholder={translate("ticket.replyPlaceholder")}
          ref={field}
          rows={1}
          style={{ resize: "none" }}
          value={message}
        />
        <Button
          aria-label={translate("ticket.send")}
          className="shrink-0"
          disabled={busy || (!message.trim() && !file)}
          size="icon"
          title={translate("ticket.send")}
          type="submit"
        >
          <ArrowUp aria-hidden />
        </Button>
      </div>
    </form>
  );
}

/** How many characters before the limit the composer starts counting down. */
const COUNT_FROM = 200;

/**
 * The customer's mark for a finished conversation, from 1 to 5, given once.
 *
 * The bot asks the same question in Telegram; whichever surface answers
 * first holds the mark, and the server says so through `canRate`.
 */
function RatingCard({
  canRate,
  conversationKey,
  onRated,
  rating,
}: {
  canRate: boolean;
  conversationKey: string;
  onRated: () => Promise<void>;
  rating?: number;
}) {
  const translate = useTranslations("account.support.rating");
  const describeProblem = useSupportProblem();
  const [busy, setBusy] = useState(false);
  // The star under the pointer or the keyboard: it and the ones before it fill,
  // so the mark is seen before it is given.
  const [aim, setAim] = useState(0);

  if (rating !== undefined) {
    return (
      <div className="flex items-center gap-3 rounded-lg border border-border bg-card px-4 py-3">
        <Stars filled={rating} />
        <p className="text-[12.5px] text-muted-foreground">{translate("given", { rating })}</p>
      </div>
    );
  }
  if (!canRate) {
    return null;
  }

  async function rate(mark: number) {
    setBusy(true);
    try {
      await apiFetch(`${conversationKey}/rating`, {
        method: "POST",
        body: JSON.stringify({ rating: mark }),
      });
      await onRated();
      toast.success(translate("thanks"));
    } catch (rateError) {
      toast.error(describeProblem(rateError));
    } finally {
      setBusy(false);
    }
  }

  return (
    <section
      aria-labelledby="ticket-rating-title"
      className="space-y-3 rounded-lg border border-border bg-card px-4 py-3.5"
    >
      <div className="space-y-1">
        <p className="font-semibold text-[13.5px]" id="ticket-rating-title">
          {translate("title")}
        </p>
        <p className="text-[12.5px] text-muted-foreground leading-relaxed">
          {translate("description")}
        </p>
      </div>
      {/* Five stars in a row, each a control of its own: one tap gives the
          mark. They touch, so the preview does not blink between two of them. */}
      <div className="flex">
        {MARKS.map((mark) => (
          <Button
            aria-label={translate("mark", { mark })}
            disabled={busy}
            key={mark}
            onBlur={() => setAim(0)}
            onClick={() => void rate(mark)}
            onFocus={() => setAim(mark)}
            onPointerEnter={() => setAim(mark)}
            onPointerLeave={() => setAim(0)}
            size="icon"
            variant="ghost"
          >
            <Star
              aria-hidden
              className={cn(
                "size-6",
                mark <= aim ? "fill-current text-warning" : "text-subtle-foreground",
              )}
            />
          </Button>
        ))}
      </div>
    </section>
  );
}

const MARKS = [1, 2, 3, 4, 5];

/** A mark already given, drawn the way it was chosen. */
function Stars({ filled }: { filled: number }) {
  return (
    <span aria-hidden className="flex shrink-0 gap-1 text-warning">
      {MARKS.map((mark) => (
        <Star
          className={mark <= filled ? "fill-current" : "text-subtle-foreground"}
          key={mark}
          size={16}
        />
      ))}
    </span>
  );
}
