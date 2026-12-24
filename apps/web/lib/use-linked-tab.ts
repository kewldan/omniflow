"use client";

import { useSearchParams } from "next/navigation";
import { useState } from "react";

/**
 * The open tab of a page, which a link can choose with `?tab=`.
 *
 * The address only picks where the page opens. Switching tabs by hand stays
 * local, so it neither fills the history nor disturbs the filters a tab keeps
 * in the same query string. A name the page does not have opens the default.
 */
export function useLinkedTab<Tab extends string>(tabs: readonly Tab[], fallback: Tab) {
  const requested = useSearchParams().get("tab");
  return useState<string>(tabs.find((tab) => tab === requested) ?? fallback);
}
