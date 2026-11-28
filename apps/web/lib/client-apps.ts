/**
 * The VPN clients whose icons the panel carries.
 *
 * The connect catalogue is the operator's and names a client by text alone, so
 * the icon is found by that name. These are the clients' own store icons, kept
 * under `public/clients` and shown only beside the client they belong to — the
 * way a customer recognises the app they are about to install. A client not
 * listed here is drawn with its initial instead; nothing is guessed.
 */
const LOGOS: Record<string, string> = {
  happ: "/clients/happ.webp",
  hiddify: "/clients/hiddify.webp",
  incy: "/clients/incy.webp",
  streisand: "/clients/streisand.webp",
  v2raytun: "/clients/v2raytun.webp",
};

/** The icon for a client by the name the catalogue gives it, or nothing. */
export function clientLogo(name: string): string | undefined {
  return LOGOS[name.toLowerCase().replace(/[^a-z0-9]/g, "")];
}

/**
 * A device's system as one phrase: "iOS 18.1", "Windows 11".
 *
 * Clients report the two halves loosely — Windows as "10_10.0.19045" under a
 * platform of "Windows", or as "10.0" under "Windows 11" — so the version is
 * cut at the build number and dropped where the platform already carries one.
 */
export function systemLabel(platform: string | undefined, version: string | undefined): string {
  const name = (platform ?? "").trim();
  const number = (version ?? "").trim().split("_")[0];
  if (!name || !number || /\d/.test(name)) {
    return name;
  }
  return `${name} ${number}`;
}
