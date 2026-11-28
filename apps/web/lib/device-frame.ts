/**
 * Which picture a device gets.
 *
 * The device list names a device the way its VPN client reported it — "iPhone
 * 15 Pro Max", "samsung SM-S938B", "DESKTOP-4F2K1_x86_64" — and that string is
 * all there is to go on. This reads it into a shape to draw: nothing more than
 * a silhouette the customer recognises as theirs. It is decoration and never a
 * claim: a model this cannot place is drawn as the plainest device of its
 * platform, not guessed at.
 *
 * The families and their weights come from what the service's customers
 * actually connect: phones first (iPhone and Android in near-equal numbers),
 * then Windows, Macs, iPads, televisions, and a handful of headsets.
 */

/** The cutout at the top of a phone's screen, or the lack of one. */
export type PhoneFace =
  /** A pill inside the screen: iPhone 14 Pro and everything since. */
  | "island"
  /** A notch hanging from the top edge: iPhone X to 14, and the 16e. */
  | "notch"
  /** A notch as wide as the first ones: iPhone X to 12. */
  | "notch-wide"
  /** Forehead, chin, and a home button: iPhone 8 and the SE. */
  | "home"
  /** A camera hole in the middle: most Android phones. */
  | "punch"
  /** A camera hole in the corner. */
  | "punch-corner"
  /** A pill in the corner: recent Huawei and Honor. */
  | "pill-corner";

export type DeviceFrame =
  | { shape: "phone"; face: PhoneFace; size: "small" | "regular" | "large"; boxy: boolean }
  | { shape: "flip" }
  | { shape: "fold" }
  | { shape: "tablet"; home: boolean }
  | { shape: "laptop"; notch: boolean }
  | { shape: "desktop"; chin: boolean }
  | { shape: "tv" }
  | { shape: "headset" };

const PHONE: Extract<DeviceFrame, { shape: "phone" }> = {
  boxy: false,
  face: "punch",
  shape: "phone",
  size: "regular",
};

/** An iPhone by its marketing name; an unnamed one is drawn as the current design. */
function iphone(name: string): DeviceFrame {
  const size = /\b(pro max|plus|max)\b/.test(name)
    ? "large"
    : /\bmini\b|\bse\b/.test(name)
      ? "small"
      : "regular";
  const frame = (face: PhoneFace): DeviceFrame => ({ boxy: false, face, shape: "phone", size });
  if (/\bse\b/.test(name)) {
    return frame("home");
  }
  if (/\b16e\b/.test(name)) {
    return frame("notch");
  }
  if (/\bair\b/.test(name)) {
    return frame("island");
  }
  if (/\biphone x[sr]?\b/.test(name)) {
    return frame("notch-wide");
  }
  // "iPhone 15 Pro", "iPhone 6s" — not "iPhone19,3", which is a hardware
  // identifier and says nothing a customer would recognise.
  const generation = Number(/\biphone (\d{1,2})(?![\d,])/.exec(name)?.[1] ?? Number.NaN);
  if (Number.isNaN(generation)) {
    return frame("island");
  }
  if (generation <= 8) {
    return frame("home");
  }
  if (generation <= 12) {
    return frame("notch-wide");
  }
  if (generation === 13 || (generation === 14 && !/\bpro\b/.test(name))) {
    return frame("notch");
  }
  return frame("island");
}

/** An Android phone or tablet by the maker's model code. */
function android(name: string): DeviceFrame {
  if (/\bquest\b|\bpico\b/.test(name)) {
    return { shape: "headset" };
  }
  if (/\btv\b|\bmitv\b|\bmibox\b|\bbravia\b/.test(name)) {
    return { shape: "tv" };
  }
  if (/\brazr\b|\bflip\b|\bsm-f7\d/.test(name)) {
    return { shape: "flip" };
  }
  if (/\bfold\b|\bsm-f9\d/.test(name)) {
    return { shape: "fold" };
  }
  // Samsung's tablets are SM-X and SM-T (SM-P with a pen); Lenovo's are TB;
  // "pad" and "tab" cover the makers who say so in the name.
  if (/\bsm-[xtp]\d|\btb\d{3}|\bpad\b|\btab\b|\btablet\b/.test(name)) {
    return { home: false, shape: "tablet" };
  }
  // Galaxy S Ultra: SM-S9x8. The one Android phone with corners that square.
  if (/\bsm-s9\d8/.test(name)) {
    return { ...PHONE, boxy: true, size: "large" };
  }
  if (/\bhuawei\b|\bhonor\b/.test(name)) {
    return { ...PHONE, face: "pill-corner" };
  }
  if (/\brealme\b|\brmx\d|\boppo\b|\bcph\d|\bvivo\b|\binfinix\b|\btecno\b/.test(name)) {
    return { ...PHONE, face: "punch-corner" };
  }
  return PHONE;
}

/**
 * Reads a device's reported platform and model into the frame to draw.
 *
 * Both arguments are whatever the client sent, in any case, possibly empty.
 */
export function deviceFrame(platform: string | undefined, model: string | undefined): DeviceFrame {
  const os = (platform ?? "").toLowerCase();
  const name = (model ?? "").toLowerCase();

  if (/\bquest\b|\bpico\b/.test(name)) {
    return { shape: "headset" };
  }
  if (os.includes("tv") || /\bapple tv\b|\bsmart tv\b|\bandroid tv\b/.test(name)) {
    return { shape: "tv" };
  }
  if (name.includes("ipad") || os.includes("ipados") || os.includes("designed for ipad")) {
    // The last iPads with a home button: the numbered ones up to the ninth,
    // and the 10.5-inch Pro.
    const numbered = Number(/\bipad \((\d+)(?:st|nd|rd|th) generation\)/.exec(name)?.[1] ?? 0);
    return { home: (numbered > 0 && numbered <= 9) || name.includes("10.5"), shape: "tablet" };
  }
  if (name.includes("iphone") || os === "ios") {
    return iphone(name);
  }
  if (name.includes("imac")) {
    return { chin: true, shape: "desktop" };
  }
  if (os.includes("mac") || /\bmac(book)?\b/.test(name)) {
    return { notch: true, shape: "laptop" };
  }
  if (os.includes("android")) {
    return android(name);
  }
  if (os.includes("windows")) {
    // Windows names a machine DESKTOP-… unless its maker said otherwise, so the
    // prefix is the one hint there is; everything else is drawn as a laptop.
    return name.startsWith("desktop") || /^pc\b/.test(name)
      ? { chin: false, shape: "desktop" }
      : { notch: false, shape: "laptop" };
  }
  if (os.includes("linux")) {
    return { notch: false, shape: "laptop" };
  }
  // No platform at all: the model alone, read as an Android code would be.
  return name ? android(name) : PHONE;
}

/**
 * The frame for the device a browser is running on, from its user agent.
 *
 * Android says its model in the agent string; an iPhone does not, and is drawn
 * as the current design. Used to picture "this device" before anything is
 * connected.
 */
export function browserDeviceFrame(userAgent: string, touchPoints = 0): DeviceFrame {
  const agent = userAgent.toLowerCase();
  if (agent.includes("iphone")) {
    return iphone("");
  }
  // An iPad asks for desktop sites as a Mac; only its touch screen gives it away.
  if (agent.includes("ipad") || (agent.includes("macintosh") && touchPoints > 1)) {
    return { home: false, shape: "tablet" };
  }
  if (agent.includes("android")) {
    const model = /android [\d.]+; ([^;)]+?)(?: build\/|[;)])/.exec(agent)?.[1] ?? "";
    // Chrome sends "K" in place of the model unless asked for it.
    const frame = android(model === "k" ? "" : model);
    return frame.shape === "phone" && !agent.includes("mobile")
      ? { home: false, shape: "tablet" }
      : frame;
  }
  if (agent.includes("macintosh") || agent.includes("mac os")) {
    return { notch: true, shape: "laptop" };
  }
  if (agent.includes("windows") || agent.includes("linux") || agent.includes("cros")) {
    return { notch: false, shape: "laptop" };
  }
  return PHONE;
}
