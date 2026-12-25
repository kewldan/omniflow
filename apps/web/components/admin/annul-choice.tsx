"use client";

import { Checkbox } from "@omniflow/ui/checkbox";
import { Label } from "@omniflow/ui/label";
import { useTranslations } from "next-intl";
import { useId } from "react";

import { useSession } from "@/lib/session";

/**
 * Whether a suspension also disables the customer's running subscriptions.
 *
 * Suspending alone closes the bot, the panel, and purchases; the VPN already
 * issued keeps working. Changing a subscription needs its own permission, so
 * without it the choice is shown, unavailable, with the reason.
 */
export function AnnulChoice({
  checked,
  onChange,
}: {
  checked: boolean;
  onChange: (checked: boolean) => void;
}) {
  const translate = useTranslations("admin.banDialog");
  const { can } = useSession();
  const allowed = can("subscriptions.write");
  const id = useId();
  return (
    <div className="flex items-start gap-2">
      <Checkbox
        checked={allowed && checked}
        disabled={!allowed}
        id={id}
        onCheckedChange={(value) => onChange(value === true)}
      />
      <div className="flex flex-col gap-0.5">
        <Label className="font-normal" htmlFor={id}>
          {translate("annul")}
        </Label>
        <span className="text-muted-foreground text-xs">
          {allowed ? translate("annulHint") : translate("annulForbidden")}
        </span>
      </div>
    </div>
  );
}
