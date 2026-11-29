"use client";

import { LoyaltyStanding } from "@/components/account/account/loyalty-standing";

/**
 * The loyalty ladder in full: the customer's tier, the tiers above and below,
 * and how a tier is earned. The rewards overview shows the discount and how
 * far the next one is; this is where it sends somebody who wants the rules.
 */
export default function LoyaltyPage() {
  return (
    <div className="animate-step-in">
      <LoyaltyStanding />
    </div>
  );
}
