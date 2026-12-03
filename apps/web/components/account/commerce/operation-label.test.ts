import { describe, expect, test } from "bun:test";

import { operationLabel } from "@/components/account/commerce/operation-label";

describe("operationLabel", () => {
  test("a purchase on its own is a purchase", () => {
    expect(operationLabel("purchase", ["purchase"])).toBe("purchase");
  });

  test("a purchase beside a renewal says it opens another subscription", () => {
    expect(operationLabel("purchase", ["extension", "purchase"])).toBe("additional");
    expect(operationLabel("extension", ["extension", "purchase"])).toBe("extension");
  });

  test("an operation the panel does not know is labelled generically", () => {
    expect(operationLabel("renewal", ["renewal"])).toBe("unknown");
  });
});
