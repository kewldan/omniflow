"use client";

import { cn } from "@omniflow/ui/lib/utils";
import { ChevronRight } from "lucide-react";
import type { ComponentType } from "react";

/**
 * A row that does something instead of leading somewhere.
 *
 * It looks like the menu rows around it — an icon, a name, a line of
 * explanation — because that is how the customer finds it; what it opens is a
 * confirmation. A consequential action used to announce itself with a red
 * panel and a red button on the page, where it was the loudest thing a person
 * saw each time they came to rename a subscription. The warning belongs to the
 * moment of doing it: the row is quiet, and the dialog it opens is not.
 */
export function ActionRow({
  description,
  disabled,
  icon: Icon,
  label,
  onPress,
  tone = "neutral",
}: {
  description: string;
  disabled?: boolean;
  icon: ComponentType<{ className?: string }>;
  label: string;
  onPress: () => void;
  /** `danger` colours the name, for an action that gives something up. */
  tone?: "neutral" | "danger";
}) {
  return (
    <button
      className="flex w-full items-center gap-3 px-4 py-3.5 text-left transition-colors hover:bg-accent focus-visible:bg-accent focus-visible:outline-2 focus-visible:outline-ring focus-visible:-outline-offset-2 disabled:opacity-50"
      disabled={disabled}
      onClick={onPress}
      type="button"
    >
      <Icon aria-hidden className="size-4 shrink-0 text-muted-foreground" />
      <span className="min-w-0 flex-1">
        <span
          className={cn("block font-semibold text-[15px]", tone === "danger" && "text-destructive")}
        >
          {label}
        </span>
        <span className="mt-0.5 block text-[12px] text-subtle-foreground leading-snug">
          {description}
        </span>
      </span>
      <ChevronRight aria-hidden className="size-4 shrink-0 text-subtle-foreground" />
    </button>
  );
}
