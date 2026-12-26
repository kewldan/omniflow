/**
 * The puzzle a browser solves before the API sends a sign-in e-mail.
 *
 * The form mails whatever address is typed, so a script could use it to write
 * to strangers. Finding a number whose hash starts with enough zero bits takes
 * a fraction of a second here and adds up for somebody sending thousands. The
 * customer sees nothing, and no third-party script is loaded: those are blocked
 * on some of the networks people come to a VPN from.
 *
 * The hash is written out because `crypto.subtle` answers asynchronously, which
 * is far too slow for a hundred thousand tiny hashes, and does not exist on a
 * plain-HTTP installation at all.
 */
import { apiFetch } from "./api";

export type EmailChallenge = { bits: number; challenge: string; expiresAt: string };
export type EmailProof = { challenge: string; solution: string };

const K = new Uint32Array([
  0x428a2f98, 0x71374491, 0xb5c0fbcf, 0xe9b5dba5, 0x3956c25b, 0x59f111f1, 0x923f82a4, 0xab1c5ed5,
  0xd807aa98, 0x12835b01, 0x243185be, 0x550c7dc3, 0x72be5d74, 0x80deb1fe, 0x9bdc06a7, 0xc19bf174,
  0xe49b69c1, 0xefbe4786, 0x0fc19dc6, 0x240ca1cc, 0x2de92c6f, 0x4a7484aa, 0x5cb0a9dc, 0x76f988da,
  0x983e5152, 0xa831c66d, 0xb00327c8, 0xbf597fc7, 0xc6e00bf3, 0xd5a79147, 0x06ca6351, 0x14292967,
  0x27b70a85, 0x2e1b2138, 0x4d2c6dfc, 0x53380d13, 0x650a7354, 0x766a0abb, 0x81c2c92e, 0x92722c85,
  0xa2bfe8a1, 0xa81a664b, 0xc24b8b70, 0xc76c51a3, 0xd192e819, 0xd6990624, 0xf40e3585, 0x106aa070,
  0x19a4c116, 0x1e376c08, 0x2748774c, 0x34b0bcb5, 0x391c0cb3, 0x4ed8aa4a, 0x5b9cca4f, 0x682e6ff3,
  0x748f82ee, 0x78a5636f, 0x84c87814, 0x8cc70208, 0x90befffa, 0xa4506ceb, 0xbef9a3f7, 0xc67178f2,
]);
const words = new Uint32Array(64);

/** The longest message that fits one SHA-256 block with its padding. */
const ONE_BLOCK = 55;

/** The first 32 bits of the SHA-256 of an ASCII text of at most 55 characters. */
export function sha256Head(text: string): number {
  if (text.length > ONE_BLOCK) {
    throw new RangeError("the text does not fit one block");
  }
  words.fill(0, 0, 16);
  for (let index = 0; index < text.length; index++) {
    words[index >> 2] |= text.charCodeAt(index) << (24 - (index % 4) * 8);
  }
  words[text.length >> 2] |= 0x80 << (24 - (text.length % 4) * 8);
  words[15] = text.length * 8;
  for (let index = 16; index < 64; index++) {
    const x = words[index - 15];
    const y = words[index - 2];
    const s0 = ((x >>> 7) | (x << 25)) ^ ((x >>> 18) | (x << 14)) ^ (x >>> 3);
    const s1 = ((y >>> 17) | (y << 15)) ^ ((y >>> 19) | (y << 13)) ^ (y >>> 10);
    words[index] = words[index - 16] + s0 + words[index - 7] + s1;
  }
  let a = 0x6a09e667;
  let b = 0xbb67ae85 | 0;
  let c = 0x3c6ef372;
  let d = 0xa54ff53a | 0;
  let e = 0x510e527f;
  let f = 0x9b05688c | 0;
  let g = 0x1f83d9ab;
  let h = 0x5be0cd19;
  for (let index = 0; index < 64; index++) {
    const s1 = ((e >>> 6) | (e << 26)) ^ ((e >>> 11) | (e << 21)) ^ ((e >>> 25) | (e << 7));
    const t1 = (h + s1 + ((e & f) ^ (~e & g)) + K[index] + words[index]) | 0;
    const s0 = ((a >>> 2) | (a << 30)) ^ ((a >>> 13) | (a << 19)) ^ ((a >>> 22) | (a << 10));
    const t2 = (s0 + ((a & b) ^ (a & c) ^ (b & c))) | 0;
    h = g;
    g = f;
    f = e;
    e = (d + t1) | 0;
    d = c;
    c = b;
    b = a;
    a = (t1 + t2) | 0;
  }
  return (a + 0x6a09e667) >>> 0;
}

/** Hashes between two looks at the clock. */
const BATCH = 512;
/** How long the page may be held at a time, so typing stays smooth. */
const SLICE_MS = 8;

/** Finds the answer, giving the page back to the browser between slices. */
export async function solveEmailChallenge(challenge: string, bits: number): Promise<string> {
  if (bits < 0 || bits > 32) {
    throw new RangeError("unsupported difficulty");
  }
  let number = 0;
  for (;;) {
    const until = performance.now() + SLICE_MS;
    do {
      for (let step = 0; step < BATCH; step++, number++) {
        if (Math.clz32(sha256Head(`${challenge}:${number}`)) >= bits) {
          return String(number);
        }
      }
    } while (performance.now() < until);
    await new Promise((resolve) => setTimeout(resolve, 0));
  }
}

/** A proof with the moment it stops being worth sending. */
export type PreparedProof = { proof: EmailProof; staleAt: number };

/**
 * How long a prepared proof is used for. Shorter than the API's ten minutes and
 * counted on this device, so a wrong clock cannot make a good proof look old.
 */
const FRESH_MS = 8 * 60_000;

export async function prepareEmailProof(): Promise<PreparedProof> {
  const staleAt = Date.now() + FRESH_MS;
  const { bits, challenge } = await apiFetch<EmailChallenge>("/v1/account/auth/email/challenge");
  return { proof: { challenge, solution: await solveEmailChallenge(challenge, bits) }, staleAt };
}
