"use client";

import { ConfirmDialog } from "@omniflow/ui/confirm-dialog";
import { toast } from "@omniflow/ui/toast";
import { CircleX } from "lucide-react";
import { useRouter } from "next/navigation";
import { useTranslations } from "next-intl";
import { useRef, useState } from "react";

import { ActionRow } from "@/components/account/action-row";
import { useReauthentication } from "@/components/account/reauth";
import { apiFetch } from "@/lib/api";

import { useProblemMessage } from "./reasons";

/**
 * Closing one of several subscriptions.
 *
 * The time it has left is given up and nothing is refunded, so the customer
 * types a phrase to confirm, and a stale sign-in is asked to sign in again
 * first. The first subscription is never offered this: the server refuses it.
 *
 * On the page it is a row among the subscription's other controls; the warning
 * is said in full in the confirmation, which is when it is needed.
 */
export function CloseSubscription({ subscriptionId }: { subscriptionId: string }) {
  const translate = useTranslations("account.closeSubscription");
  const translateAccount = useTranslations("account");
  const router = useRouter();
  const problem = useProblemMessage();
  const { redirectIfRequired } = useReauthentication();
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const inFlight = useRef(false);

  async function close() {
    if (inFlight.current) {
      return;
    }
    inFlight.current = true;
    setBusy(true);
    try {
      await apiFetch(`/v1/account/subscriptions/${subscriptionId}`, { method: "DELETE" });
      toast.success(translate("closed"));
      router.push("/account");
    } catch (failure) {
      if (!redirectIfRequired(failure)) {
        toast.error(problem(failure));
      }
    } finally {
      inFlight.current = false;
      setBusy(false);
      setOpen(false);
    }
  }

  return (
    <>
      <ActionRow
        description={translate("hint")}
        disabled={busy}
        icon={CircleX}
        label={translate("action")}
        onPress={() => setOpen(true)}
        tone="danger"
      />
      <ConfirmDialog
        cancelLabel={translateAccount("actions.cancel")}
        confirmationPhrase={translate("phrase")}
        confirmationPrompt={translate("prompt")}
        confirmLabel={translate("action")}
        description={translate("warning")}
        destructive
        onConfirm={close}
        onOpenChange={setOpen}
        open={open}
        pending={busy}
        title={translate("action")}
      />
    </>
  );
}
