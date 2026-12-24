import { useLayoutEffect, useRef, useState } from "react";
import { t } from "../i18n";
import { linux } from "../api";

export type TrackLook = "go" | "wait" | "blocked" | "idle" | "ink";

export interface Track {
  title: string;
  note: string;
  look: TrackLook;
  heavy: boolean; // carries the default route ("everything else")
}

interface Props {
  motion?: "forward" | "reverse";
  vpn: Track;
  direct: Track;
  pointsTo: "vpn" | "direct";
}

const H = 240;
const MID = 120;
const VY = 67; // VPN track
const DY = 173; // Direct track
const SX = 156; // switch
const GAP_T = 0.2; // the route the points are not set for starts this far along its curve

type Pt = [number, number];
const lerp = (a: Pt, b: Pt, t: number): Pt => [a[0] + (b[0] - a[0]) * t, a[1] + (b[1] - a[1]) * t];
// The curve from the points to a track, optionally starting part-way along it (de Casteljau split).
const curveFrom = (y: number, t: number) => {
  const p: Pt[] = [[SX, MID], [SX + 50, MID], [SX + 56, y], [SX + 106, y]];
  const [a, b, c] = [lerp(p[0], p[1], t), lerp(p[1], p[2], t), lerp(p[2], p[3], t)];
  const [d, e] = [lerp(a, b, t), lerp(b, c, t)];
  const f = lerp(d, e, t);
  const n = (q: Pt) => `${q[0].toFixed(1)} ${q[1].toFixed(1)}`;
  return `M${n(f)} C${n(e)} ${n(c)} ${n(p[3])}`;
};

// Trims a label to fit by measuring it in the plan's own font (Cyrillic runs wider than Latin).
const ctx = document.createElement("canvas").getContext("2d");
export const clip = (t: string, px: number, font = "600 13px 'Segoe UI Variable Text', 'Segoe UI', sans-serif") => {
  if (!ctx) return t;
  ctx.font = font;
  if (ctx.measureText(t).width <= px) return t;
  let n = t.length;
  while (n > 3 && ctx.measureText(`${t.slice(0, n)}…`).width > px) n--;
  return `${t.slice(0, n)}…`;
};
export const NOTE_FONT = "13px 'Segoe UI Variable Text', 'Segoe UI', sans-serif";

export function TrackPlan({ motion, vpn, direct, pointsTo }: Props) {
  const box = useRef<HTMLDivElement>(null);
  const [w, setW] = useState(880);
  useLayoutEffect(() => {
    const el = box.current;
    if (!el) return;
    const ro = new ResizeObserver(([e]) => setW(Math.max(520, Math.round(e.contentRect.width))));
    ro.observe(el);
    return () => ro.disconnect();
  }, []);

  const END = Math.round(Math.min(250, Math.max(170, w * 0.27))); // the track's lamp and title
  const track = (t: Track, y: number, thrown: boolean) => {
    return (
      <g className={`track look-${t.look}${y === VY && motion ? ` signal ${motion}` : ""}${t.heavy ? " heavy" : ""}`}>
        {/* On software-rendered WebKitGTK, continuous SVG redraws can starve GTK idle callbacks. */}
        <path style={linux && motion ? { animationIterationCount: 1 } : undefined} d={`${curveFrom(y, thrown ? 0 : GAP_T)} L${w - END} ${y}`} />
        <circle className="lamp" cx={w - END + 16} cy={y} r={9} />
        <text className="t-title" x={w - END + 34} y={y - 2}>
          {t.title}
        </text>
        <text className="t-note" x={w - END + 34} y={y + 16}>
          {clip(t.note, END - 36, NOTE_FONT)}
          <title>{t.note}</title>
        </text>
      </g>
    );
  };

  return (
    <div className="plan" ref={box}>
      <p className="sr-only">
        {t("plan.sr", { vpn: vpn.note, direct: direct.note, to: pointsTo === "vpn" ? t("plan.toVpn") : t("plan.toDirect") })}
      </p>
      <svg width={w} height={H} viewBox={`0 0 ${w} ${H}`} aria-hidden="true">
        <g className="pc" aria-hidden="true">
          <rect x={0} y={MID - 18} width={92} height={36} />
          <text x={46} y={MID + 5}>
            {t("plan.thisPC")}
          </text>
          <line x1={92} y1={MID} x2={SX} y2={MID} />
        </g>
        <g aria-hidden="true">
          {track(vpn, VY, pointsTo === "vpn")}
          {track(direct, DY, pointsTo === "direct")}
        </g>
        <circle className="points" cx={SX} cy={MID} r={7} aria-hidden="true" />
      </svg>
    </div>
  );
}
