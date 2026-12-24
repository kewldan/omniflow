import { InfoTip } from "@omniflow/ui/info-tip";
import Link from "next/link";
import type { ReactNode } from "react";

/**
 * A metric's name, the ⓘ that says exactly what was counted, and the link to
 * the list behind the number.
 *
 * The link covers its nearest positioned ancestor, so the whole tile or row is
 * the target while the ⓘ stays a button of its own above it: a button nested
 * in a link would be neither.
 */
export function MetricLabel({
  children,
  definition,
  href,
}: {
  children: ReactNode;
  definition: string;
  href?: string;
}) {
  return (
    <span className="flex min-w-0 items-center gap-1.5">
      {href ? (
        <Link
          className="min-w-0 after:absolute after:inset-0 after:rounded-[inherit] focus-visible:outline-none focus-visible:after:outline-2 focus-visible:after:outline-ring"
          href={href}
        >
          {children}
        </Link>
      ) : (
        <span className="min-w-0">{children}</span>
      )}
      <InfoTip className="relative z-10">{definition}</InfoTip>
    </span>
  );
}
