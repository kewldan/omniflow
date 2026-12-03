/** The lifecycle operations `applyEligibility` can offer. */
export const OPERATIONS = ["purchase", "extension", "upgrade", "downgrade"];

/**
 * The message key an operation is labelled with. A `purchase` offered beside
 * another operation opens a second subscription next to the one the customer
 * already has, and says so: a bare "Buy" there read as renewing, and a
 * customer who meant to renew got a new subscription with a new link.
 */
export function operationLabel(operation: string, offered: readonly string[]): string {
  if (!OPERATIONS.includes(operation)) {
    return "unknown";
  }
  return operation === "purchase" && offered.length > 1 ? "additional" : operation;
}
