/// <reference types="bun" />
import { describe, expect, test } from "bun:test";
import { createHash } from "node:crypto";

import { sha256Head, solveEmailChallenge } from "./email-proof";

const reference = (text: string) => createHash("sha256").update(text).digest().readUInt32BE(0);

describe("sha256Head", () => {
  test("agrees with the platform for every length that fits one block", () => {
    for (let length = 0; length <= 55; length++) {
      const text = "Az09-_:".repeat(8).slice(0, length);
      expect(sha256Head(text)).toBe(reference(text));
    }
  });

  test("refuses a text that needs a second block", () => {
    expect(() => sha256Head("a".repeat(56))).toThrow(RangeError);
  });
});

describe("solveEmailChallenge", () => {
  test("finds an answer the API would accept", async () => {
    const challenge = "q".repeat(43);
    const solution = await solveEmailChallenge(challenge, 12);
    expect(solution).toMatch(/^\d{1,11}$/);
    expect(Math.clz32(reference(`${challenge}:${solution}`))).toBeGreaterThanOrEqual(12);
  });
});
