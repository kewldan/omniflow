import { type ReactNode, useId } from "react";

import type { DeviceFrame, PhoneFace } from "@/lib/device-frame";

/** A rectangle of the drawing, in its own 64×64 units. */
type Area = { x: number; y: number; width: number; height: number; radius: number };

/**
 * What the device's screen is showing.
 *
 * - `app`: the VPN client, connected — how a device in the list is drawn.
 * - `home`: the home screen with the client's icon on it, waiting to be opened.
 * - `open`: the client open and not yet connected.
 * - `connected`: the client reporting that it is.
 */
export type DeviceScene = "app" | "home" | "open" | "connected";

/**
 * The materials. A device is drawn in its own colours — graphite and glass,
 * aluminium, a dark interface — rather than the page's, because it is a
 * picture of a thing and has to look like the thing on either theme. Only the
 * accent on the screen is the installation's own.
 */
const GLASS = "#07080b";
const DISPLAY = "#11131b";
const EDGE = { stroke: "#8b8f99", strokeOpacity: 0.55, strokeWidth: 0.4 };

const PHONE_SIZE = {
  large: { height: 61, width: 30 },
  regular: { height: 56, width: 27 },
  small: { height: 50, width: 24 },
} as const;

/**
 * A device, drawn as a mock-up: its shell, and on its screen the VPN client.
 *
 * One silhouette per family the customers actually connect — the faces of the
 * iPhone, the common Android cutouts, tablets, laptops, monitors, televisions,
 * a headset. It is sized by a number rather than a class: each place draws it
 * at its own size, and a utility per size is a rule in the stylesheet every
 * page loads.
 */
export function DeviceFrameArt({
  className,
  frame,
  ghost = false,
  initial = "",
  logo,
  scene = "app",
  size,
  title,
}: {
  className?: string;
  frame: DeviceFrame;
  /** An empty place for a device: the outline alone, dashed. */
  ghost?: boolean;
  /** The client's first letter, drawn on its icon where there is no logo for it. */
  initial?: string;
  /** The client's icon, as an address on this origin. */
  logo?: string;
  scene?: DeviceScene;
  /** The side of the square the picture is drawn in, in CSS pixels. */
  size: number;
  /** Names the picture for a screen reader; without it the picture is decoration. */
  title?: string;
}) {
  const id = useId().replace(/[^a-zA-Z0-9]/g, "");
  const paint = {
    alu: `url(#${id}a)`,
    glow: `url(#${id}g)`,
    ok: `url(#${id}o)`,
    rim: `url(#${id}r)`,
    wall: `url(#${id}w)`,
  };
  const drawing = draw(frame, paint);

  return (
    <svg
      aria-hidden={title ? undefined : true}
      aria-label={title}
      className={className}
      height={size}
      role={title ? "img" : undefined}
      viewBox="0 0 64 64"
      width={size}
      xmlns="http://www.w3.org/2000/svg"
    >
      {ghost ? (
        <g
          fill="none"
          strokeDasharray="3 2.4"
          strokeLinecap="round"
          strokeWidth="1.3"
          style={{ stroke: "var(--subtle-foreground)" }}
        >
          {drawing.outline}
        </g>
      ) : (
        <>
          <defs>
            <linearGradient id={`${id}r`} x1="0" x2="0" y1="0" y2="1">
              <stop offset="0" stopColor="#9a9da6" />
              <stop offset="0.5" stopColor="#5d6069" />
              <stop offset="1" stopColor="#3b3d45" />
            </linearGradient>
            <linearGradient id={`${id}a`} x1="0" x2="0" y1="0" y2="1">
              <stop offset="0" stopColor="#e3e5ea" />
              <stop offset="1" stopColor="#a4a8b1" />
            </linearGradient>
            <radialGradient id={`${id}g`}>
              <stop offset="0" stopOpacity="0.6" style={{ stopColor: "var(--primary)" }} />
              <stop offset="1" stopOpacity="0" style={{ stopColor: "var(--primary)" }} />
            </radialGradient>
            <radialGradient id={`${id}o`}>
              <stop offset="0" stopColor="#34d399" stopOpacity="0.55" />
              <stop offset="1" stopColor="#34d399" stopOpacity="0" />
            </radialGradient>
            <linearGradient id={`${id}w`} x1="0" x2="1" y1="0" y2="1">
              <stop offset="0" stopColor="#27306b" />
              <stop offset="0.55" stopColor="#4a2f6e" />
              <stop offset="1" stopColor="#151726" />
            </linearGradient>
            {drawing.screen && (
              <clipPath id={`${id}c`}>
                <Rect area={drawing.screen} />
              </clipPath>
            )}
          </defs>
          {drawing.behind}
          {drawing.shell}
          {drawing.screen && (
            <g clipPath={`url(#${id}c)`}>
              <Rect area={drawing.screen} fill={DISPLAY} />
              {scene === "home" ? (
                <Home area={drawing.screen} id={id} initial={initial} logo={logo} paint={paint} />
              ) : (
                <Client
                  area={drawing.screen}
                  paint={paint}
                  state={scene === "open" ? "off" : scene === "connected" ? "ok" : "on"}
                />
              )}
              {/* Light across the glass, from the top-left corner. */}
              <path
                d={`M${drawing.screen.x} ${drawing.screen.y} h${drawing.screen.width * 0.62} L${drawing.screen.x} ${drawing.screen.y + drawing.screen.height * 0.5} Z`}
                fill="#fff"
                opacity="0.045"
              />
            </g>
          )}
          {drawing.front}
        </>
      )}
    </svg>
  );
}

type Paint = { alu: string; glow: string; ok: string; rim: string; wall: string };

function Rect({ area, fill }: { area: Area; fill?: string }) {
  return (
    <rect
      fill={fill}
      height={area.height}
      rx={area.radius}
      width={area.width}
      x={area.x}
      y={area.y}
    />
  );
}

/**
 * The VPN client on the screen: the round button every one of them is built
 * around, what it says under it, and the server it is using.
 *
 * Sized from the screen it is given, so it sits in a phone as it does in a
 * television; a wide screen gets the server list beside the button, which is
 * how the desktop clients are laid out.
 */
function Client({ area, paint, state }: { area: Area; paint: Paint; state: "on" | "off" | "ok" }) {
  const tall = area.height >= area.width;
  const unit = tall ? area.width : area.height;
  const centre = tall
    ? { x: area.x + area.width / 2, y: area.y + area.height * 0.4 }
    : { x: area.x + area.width * 0.66, y: area.y + area.height * 0.44 };
  const ring = unit * (tall ? 0.27 : 0.24);
  const accent = state === "ok" ? "#34d399" : state === "on" ? undefined : "#ffffff";

  return (
    <>
      {!tall && (
        <>
          <rect
            fill="#fff"
            height={area.height}
            opacity="0.05"
            width={area.width * 0.32}
            x={area.x}
            y={area.y}
          />
          {[0, 1, 2].map((row) => (
            <rect
              fill="#fff"
              height={unit * 0.09}
              key={row}
              opacity={row === 0 ? 0.34 : 0.14}
              rx={unit * 0.03}
              width={area.width * 0.24}
              x={area.x + area.width * 0.04}
              y={area.y + unit * (0.2 + row * 0.19)}
            />
          ))}
        </>
      )}
      <circle
        cx={centre.x}
        cy={centre.y}
        fill={state === "ok" ? paint.ok : paint.glow}
        opacity={state === "off" ? 0.4 : 1}
        r={unit * 0.85}
      />
      <circle
        cx={centre.x}
        cy={centre.y}
        fill="#171a25"
        r={ring}
        strokeOpacity={state === "off" ? 0.3 : 1}
        strokeWidth={unit * 0.045}
        style={{ stroke: accent ?? "var(--primary)" }}
      />
      {state === "ok" ? (
        <path
          d={`M${centre.x - ring * 0.42} ${centre.y + ring * 0.02} l${ring * 0.3} ${ring * 0.3} l${ring * 0.56} ${-ring * 0.6}`}
          fill="none"
          stroke="#fff"
          strokeLinecap="round"
          strokeLinejoin="round"
          strokeWidth={ring * 0.17}
        />
      ) : (
        <g
          fill="none"
          opacity={state === "off" ? 0.7 : 1}
          stroke="#fff"
          strokeLinecap="round"
          strokeWidth={ring * 0.15}
        >
          <path
            d={`M${centre.x - ring * 0.3} ${centre.y - ring * 0.24} A${ring * 0.42} ${ring * 0.42} 0 1 0 ${centre.x + ring * 0.3} ${centre.y - ring * 0.24}`}
          />
          <path d={`M${centre.x} ${centre.y - ring * 0.5} V${centre.y - ring * 0.04}`} />
        </g>
      )}
      <rect
        fill="#fff"
        height={unit * 0.07}
        opacity={state === "off" ? 0.4 : 0.92}
        rx={unit * 0.035}
        width={unit * 0.46}
        x={centre.x - unit * 0.23}
        y={centre.y + ring + unit * 0.13}
      />
      <rect
        fill="#fff"
        height={unit * 0.05}
        opacity="0.34"
        rx={unit * 0.025}
        width={unit * 0.3}
        x={centre.x - unit * 0.15}
        y={centre.y + ring + unit * 0.25}
      />
      {tall && (
        <>
          <rect
            fill="#fff"
            height={unit * 0.22}
            opacity="0.08"
            rx={unit * 0.07}
            width={unit * 0.8}
            x={area.x + unit * 0.1}
            y={area.y + area.height - unit * 0.36}
          />
          <circle
            cx={area.x + unit * 0.22}
            cy={area.y + area.height - unit * 0.25}
            fill="#a5b4fc"
            r={unit * 0.05}
          />
          <rect
            fill="#fff"
            height={unit * 0.05}
            opacity="0.5"
            rx={unit * 0.025}
            width={unit * 0.36}
            x={area.x + unit * 0.32}
            y={area.y + area.height - unit * 0.275}
          />
        </>
      )}
    </>
  );
}

/**
 * The home screen, with the client's own icon on it — the first thing a
 * customer setting up looks for. The other icons are blanks: they are the rest
 * of somebody's phone, not anything this page knows about.
 */
function Home({
  area,
  id,
  initial,
  logo,
  paint,
}: {
  area: Area;
  id: string;
  initial: string;
  logo?: string;
  paint: Paint;
}) {
  const tall = area.height >= area.width;
  const unit = tall ? area.width : area.height;
  const tile = unit * (tall ? 0.2 : 0.16);
  const blank = (x: number, y: number, key: string) => (
    <rect
      fill="#fff"
      height={tile}
      key={key}
      opacity="0.16"
      rx={tile * 0.26}
      width={tile}
      x={x}
      y={y}
    />
  );
  // Where the client's icon sits, and how large: half as big again as the rest.
  const app = tile * (tall ? 1.55 : 2.2);
  const gap = (area.width - tile * 3) / 4;
  // The grid starts under the camera and the clock, as a real one does; the
  // client takes the middle place of its middle row.
  const top = area.y + unit * 0.36;
  const pitch = tile + gap * 1.3;
  const spot = tall
    ? { x: area.x + area.width / 2 - app / 2, y: top + pitch + tile / 2 - app / 2 }
    : { x: area.x + area.width / 2 - app / 2, y: area.y + area.height * 0.4 - app / 2 };

  return (
    <>
      <Rect area={area} fill={paint.wall} />
      <circle
        cx={area.x + area.width * 0.2}
        cy={area.y + area.height * 0.18}
        fill={paint.glow}
        r={unit * 0.9}
      />
      {tall
        ? [0, 1, 2].flatMap((row) =>
            [0, 1, 2].map((column) =>
              row === 1 && column === 1
                ? null
                : blank(area.x + gap + column * (tile + gap), top + row * pitch, `${row}${column}`),
            ),
          )
        : null}
      {/* The dock. */}
      <rect
        fill="#fff"
        height={tile * 1.4}
        opacity="0.14"
        rx={tile * 0.45}
        width={tall ? area.width * 0.84 : tile * 6.6}
        x={tall ? area.x + area.width * 0.08 : area.x + area.width / 2 - tile * 3.3}
        y={area.y + area.height - tile * 1.75}
      />
      {(tall ? [0, 1, 2] : [0, 1, 2, 3, 4]).map((slot) =>
        blank(
          tall
            ? area.x + gap + slot * (tile + gap)
            : area.x + area.width / 2 - tile * 3.1 + slot * tile * 1.3,
          area.y + area.height - tile * 1.55,
          `d${slot}`,
        ),
      )}
      <defs>
        <clipPath id={`${id}i`}>
          <rect height={app} rx={app * 0.24} width={app} x={spot.x} y={spot.y} />
        </clipPath>
      </defs>
      {logo ? (
        <image
          clipPath={`url(#${id}i)`}
          height={app}
          href={logo}
          preserveAspectRatio="xMidYMid slice"
          width={app}
          x={spot.x}
          y={spot.y}
        />
      ) : (
        <>
          <rect fill="#fff" height={app} rx={app * 0.24} width={app} x={spot.x} y={spot.y} />
          <text
            dominantBaseline="central"
            fontSize={app * 0.56}
            fontWeight="700"
            style={{ fill: "var(--primary)" }}
            textAnchor="middle"
            x={spot.x + app / 2}
            y={spot.y + app / 2}
          >
            {initial.slice(0, 1).toUpperCase()}
          </text>
        </>
      )}
      <rect
        fill="none"
        height={app + unit * 0.05}
        rx={app * 0.28}
        stroke="#fff"
        strokeOpacity="0.85"
        strokeWidth={unit * 0.02}
        width={app + unit * 0.05}
        x={spot.x - unit * 0.025}
        y={spot.y - unit * 0.025}
      />
    </>
  );
}

type Drawing = {
  /** Drawn under the shell: a strap, a stand. */
  behind?: ReactNode;
  shell: ReactNode;
  screen: Area | null;
  /** Drawn over the screen: cutouts, buttons, hinges. */
  front?: ReactNode;
  /** The same device as bare shapes, for the dashed placeholder. */
  outline: ReactNode;
};

function draw(frame: DeviceFrame, paint: Paint): Drawing {
  switch (frame.shape) {
    case "phone":
      return phone(frame.face, PHONE_SIZE[frame.size], frame.boxy, paint);
    case "flip":
      return flip(paint);
    case "fold":
      return fold(paint);
    case "tablet":
      return tablet(frame.home, paint);
    case "laptop":
      return laptop(frame.notch, paint);
    case "desktop":
      return desktop(frame.chin, paint);
    case "tv":
      return television();
    default:
      return headset(paint);
  }
}

/** A camera cutout: black glass, with the faint edge that makes it visible on a dark screen. */
const CUTOUT = { fill: "#000", stroke: "#fff", strokeOpacity: 0.16, strokeWidth: 0.3 };

function phone(
  face: PhoneFace,
  size: { width: number; height: number },
  boxy: boolean,
  paint: Paint,
): Drawing {
  const { height, width } = size;
  const x = (64 - width) / 2;
  const y = (64 - height) / 2;
  const home = face === "home";
  const radius = boxy ? 3.4 : home ? 5 : 7.2;
  const side = 1.7;
  const end = home ? 7 : side;
  const screen: Area = {
    height: height - end * 2,
    radius: home ? 0.8 : Math.max(1, radius - side),
    width: width - side * 2,
    x: x + side,
    y: y + end,
  };
  const middle = 32;

  return {
    front: (
      <>
        {face === "island" && (
          <rect
            height="2.5"
            rx="1.25"
            width="8.4"
            x={middle - 4.2}
            y={screen.y + 1.9}
            {...CUTOUT}
          />
        )}
        {(face === "notch" || face === "notch-wide") && (
          <Notch middle={middle} top={screen.y} width={face === "notch" ? 9.6 : 13.6} />
        )}
        {face === "punch" && <circle cx={middle} cy={screen.y + 3} r="1.25" {...CUTOUT} />}
        {face === "punch-corner" && (
          <circle cx={screen.x + 3.5} cy={screen.y + 3.3} r="1.25" {...CUTOUT} />
        )}
        {face === "pill-corner" && (
          <rect
            height="2.4"
            rx="1.2"
            width="5.6"
            x={screen.x + 2.2}
            y={screen.y + 2.1}
            {...CUTOUT}
          />
        )}
        {home && (
          <>
            <rect fill="#3b3d45" height="0.9" rx="0.45" width="5.4" x={middle - 2.7} y={y + 3.2} />
            <circle
              cx={middle}
              cy={y + height - 3.5}
              fill="none"
              r="2"
              stroke="#5d6069"
              strokeWidth="0.7"
            />
          </>
        )}
      </>
    ),
    outline: <rect height={height} rx={radius} width={width} x={x} y={y} />,
    screen,
    shell: (
      <>
        {/* The side buttons, peeking out from behind the frame. */}
        <rect fill={paint.rim} height="6.5" rx="0.5" width="1.4" x={x + width - 0.7} y={y + 15} />
        <rect fill={paint.rim} height="4" rx="0.5" width="1.4" x={x - 0.7} y={y + 12} />
        <rect fill={paint.rim} height="4" rx="0.5" width="1.4" x={x - 0.7} y={y + 17.5} />
        <rect fill={paint.rim} height={height} rx={radius} width={width} x={x} y={y} />
        <rect
          fill={GLASS}
          height={height - 1.4}
          rx={radius - 0.7}
          width={width - 1.4}
          x={x + 0.7}
          y={y + 0.7}
        />
      </>
    ),
  };
}

/** A notch: hung from the top edge of the screen, rounded where it ends. */
function Notch({ middle, top, width }: { middle: number; top: number; width: number }) {
  const left = middle - width / 2;
  const right = middle + width / 2;
  const depth = 3;
  return (
    <path
      d={`M${left - 1} ${top} Q${left} ${top} ${left} ${top + 1} Q${left} ${top + depth} ${left + 2} ${top + depth} H${right - 2} Q${right} ${top + depth} ${right} ${top + 1} Q${right} ${top} ${right + 1} ${top} Z`}
      fill={GLASS}
    />
  );
}

function flip(paint: Paint): Drawing {
  const base = phone("punch", PHONE_SIZE.regular, false, paint);
  const x = (64 - PHONE_SIZE.regular.width) / 2;
  return {
    ...base,
    front: (
      <>
        {base.front}
        {/* The crease, and the hinge that shows at either side of it. */}
        <rect
          fill="#000"
          height="0.7"
          opacity="0.5"
          width={PHONE_SIZE.regular.width - 3.4}
          x={x + 1.7}
          y="31.65"
        />
        <rect fill={paint.rim} height="3" rx="0.6" width="1.6" x={x - 0.8} y="30.5" />
        <rect
          fill={paint.rim}
          height="3"
          rx="0.6"
          width="1.6"
          x={x + PHONE_SIZE.regular.width - 0.8}
          y="30.5"
        />
      </>
    ),
  };
}

function fold(paint: Paint): Drawing {
  return {
    front: (
      <>
        <rect fill="#000" height="46.6" opacity="0.5" width="0.7" x="31.65" y="8.7" />
        <circle cx="48" cy="11.8" r="1.2" {...CUTOUT} />
      </>
    ),
    outline: <rect height="50" rx="5" width="46" x="9" y="7" />,
    screen: { height: 46.6, radius: 3.4, width: 42.6, x: 10.7, y: 8.7 },
    shell: (
      <>
        <rect fill={paint.rim} height="50" rx="5" width="46" x="9" y="7" />
        <rect fill={GLASS} height="48.6" rx="4.3" width="44.6" x="9.7" y="7.7" />
      </>
    ),
  };
}

function tablet(home: boolean, paint: Paint): Drawing {
  const side = 2.6;
  const end = home ? 6.2 : side;
  return {
    front: (
      <>
        <circle cx="32" cy={home ? 7.1 : 5.3} fill="#2a2c34" r="0.6" />
        {home && (
          <circle cx="32" cy="56.9" fill="none" r="1.9" stroke="#5d6069" strokeWidth="0.7" />
        )}
      </>
    ),
    outline: <rect height="56" rx="5" width="42" x="11" y="4" />,
    screen: {
      height: 56 - end * 2,
      radius: home ? 0.8 : 2.8,
      width: 42 - side * 2,
      x: 11 + side,
      y: 4 + end,
    },
    shell: (
      <>
        <rect fill={paint.rim} height="56" rx="5" width="42" x="11" y="4" />
        <rect fill={GLASS} height="54.8" rx="4.4" width="40.8" x="11.6" y="4.6" />
      </>
    ),
  };
}

function laptop(notch: boolean, paint: Paint): Drawing {
  const base = "M3 44 H61 L59.3 47.3 Q58.9 48.2 57.8 48.2 H6.2 Q5.1 48.2 4.7 47.3 Z";
  return {
    front: (
      <>
        {notch && (
          <path
            d="M28.8 14.9 H35.2 V15.9 Q35.2 16.7 34.4 16.7 H29.6 Q28.8 16.7 28.8 15.9 Z"
            fill={GLASS}
          />
        )}
        <path d={base} fill={paint.alu} {...EDGE} />
        <path d="M3 44 H61 L60.6 44.9 H3.4 Z" fill="#fff" opacity="0.5" />
        <rect fill="#6f737d" height="1.1" opacity="0.6" rx="0.55" width="10" x="27" y="44" />
      </>
    ),
    outline: (
      <>
        <rect height="31" rx="2.6" width="46" x="9" y="13" />
        <path d={base} />
      </>
    ),
    screen: { height: 27.2, radius: 1.1, width: 42.2, x: 10.9, y: 14.9 },
    shell: (
      <>
        <rect fill={paint.alu} height="31" rx="2.6" width="46" x="9" y="13" {...EDGE} />
        <rect fill={GLASS} height="29.4" rx="1.9" width="44.4" x="9.8" y="13.8" />
      </>
    ),
  };
}

function desktop(chin: boolean, paint: Paint): Drawing {
  const stand = (
    <>
      <path d="M27.5 43 H36.5 L38 52 H26 Z" />
      <rect height="2.6" rx="1.3" width="26" x="19" y="51.4" />
    </>
  );
  return {
    behind: (
      <g fill={paint.alu} {...EDGE}>
        {stand}
      </g>
    ),
    front: chin ? (
      <rect fill={paint.alu} height="5.6" width="52.6" x="5.7" y="36.7" {...EDGE} />
    ) : null,
    outline: (
      <>
        <rect height="36" rx="3" width="54" x="5" y="7" />
        {stand}
      </>
    ),
    screen: { height: chin ? 27.6 : 33, radius: 1.4, width: 51, x: 6.5, y: 8.5 },
    shell: (
      <>
        <rect fill={paint.alu} height="36" rx="3" width="54" x="5" y="7" {...EDGE} />
        <rect fill={GLASS} height="34.6" rx="2.3" width="52.6" x="5.7" y="7.7" />
      </>
    ),
  };
}

function television(): Drawing {
  const feet = (
    <>
      <path d="M13 46 L10 53 H12.6 L15.6 46 Z" />
      <path d="M51 46 L54 53 H51.4 L48.4 46 Z" />
    </>
  );
  return {
    behind: <g fill="#4a4c54">{feet}</g>,
    outline: (
      <>
        <rect height="36" rx="2.2" width="58" x="3" y="10" />
        {feet}
      </>
    ),
    screen: { height: 34, radius: 1.1, width: 56, x: 4, y: 11 },
    shell: (
      <rect
        fill={GLASS}
        height="36"
        rx="2.2"
        stroke="#4a4c54"
        strokeWidth="0.6"
        width="58"
        x="3"
        y="10"
      />
    ),
  };
}

function headset(paint: Paint): Drawing {
  const strap = "M9 32 C9 12 55 12 55 32";
  return {
    behind: <path d={strap} fill="none" stroke="#8b8f99" strokeLinecap="round" strokeWidth="3.2" />,
    front: (
      <>
        {/* The visor's black face, and the three sensor windows across it. */}
        <rect fill={GLASS} height="18.4" rx="8.6" width="44.4" x="9.8" y="26.8" />
        <g fill="#2f323b">
          <rect height="7.5" rx="1.6" width="3.2" x="18.4" y="32.2" />
          <rect height="7.5" rx="1.6" width="3.2" x="30.4" y="32.2" />
          <rect height="7.5" rx="1.6" width="3.2" x="42.4" y="32.2" />
        </g>
        <path d="M14 30 Q32 25.5 50 30" fill="none" opacity="0.14" stroke="#fff" strokeWidth="1" />
      </>
    ),
    outline: (
      <>
        <path d={strap} />
        <rect height="24" rx="11" width="50" x="7" y="24" />
      </>
    ),
    screen: null,
    shell: <rect fill={paint.alu} height="24" rx="11" width="50" x="7" y="24" {...EDGE} />,
  };
}
