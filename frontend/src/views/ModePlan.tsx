import type { Mode } from "../api";
import { t } from "../i18n";
import { clip, NOTE_FONT } from "./TrackPlan";

// The small plan of one mode for the Rules help window: the heavy track carries everything else
// (the points are set for it); the listed rules ride the other track as ticks. "off" = no policy.
const W = 504;
const H = 92;
const MID = 46;
const VY = 18;
const DY = 74;
const SX = 70; // the points
const END = 268; // where the tracks end and their labels start
const GAP_T = 0.22;

type Pt = [number, number];
const lerp = (a: Pt, b: Pt, t: number): Pt => [a[0] + (b[0] - a[0]) * t, a[1] + (b[1] - a[1]) * t];
const curve = (y: number, t: number) => {
  const p: Pt[] = [
    [SX, MID],
    [SX + 36, MID],
    [SX + 40, y],
    [SX + 76, y],
  ];
  const [a, b, c] = [lerp(p[0], p[1], t), lerp(p[1], p[2], t), lerp(p[2], p[3], t)];
  const [d, e] = [lerp(a, b, t), lerp(b, c, t)];
  const f = lerp(d, e, t);
  const n = (q: Pt) => `${q[0].toFixed(1)} ${q[1].toFixed(1)}`;
  return `M${n(f)} C${n(e)} ${n(c)} ${n(p[3])}`;
};

const notes = (mode: Mode) =>
  mode === "whitelist"
    ? { vpn: t("help.listedOnly"), direct: t("plan.everythingElse") }
    : mode === "blacklist"
      ? { vpn: t("plan.everythingElse"), direct: t("help.listedPlusLocal") }
      : { vpn: t("plan.everything"), direct: t("plan.localOnly") };

export function ModePlan({ mode }: { mode: Mode }) {
  const n = notes(mode);
  const vpnHeavy = mode !== "whitelist";
  const listed = mode === "blacklist" ? "direct" : mode === "whitelist" ? "vpn" : null;

  const track = (which: "vpn" | "direct", y: number) => {
    const heavy = which === "vpn" ? vpnHeavy : !vpnHeavy;
    return (
      <g className={`track look-${which === "vpn" ? "go" : "ink"}${heavy ? " heavy" : ""}`}>
        <path d={`${curve(y, heavy ? 0 : GAP_T)} L${END} ${y}`} />
        {listed === which && [172, 182, 192, 202, 212].map((x) => <line key={x} className="tick" x1={x} x2={x} y1={y - 8} y2={y + 8} />)}
        <circle className="lamp" cx={END + 14} cy={y} r={7} />
        <text className="t-title" x={END + 28} y={y - 1}>
          {which === "vpn" ? t("plan.vpn") : t("plan.direct")}
        </text>
        <text className="t-note" x={END + 28} y={y + 15}>
          {clip(n[which], W - END - 30, NOTE_FONT)}
          <title>{n[which]}</title>
        </text>
      </g>
    );
  };

  return (
    <div className="mode-plan">
      <p className="sr-only">{t("plan.sr", { vpn: n.vpn, direct: n.direct, to: vpnHeavy ? t("plan.toVpn") : t("plan.toDirect") })}</p>
      <svg width={W} height={H} viewBox={`0 0 ${W} ${H}`} aria-hidden="true">
        <g className="pc">
          <rect x={0} y={MID - 14} width={56} height={28} />
          <text x={28} y={MID + 4.5}>
            {t("plan.thisPC")}
          </text>
          <line x1={56} y1={MID} x2={SX} y2={MID} />
        </g>
        {track("vpn", VY)}
        {track("direct", DY)}
        <circle className="points" cx={SX} cy={MID} r={6} />
      </svg>
    </div>
  );
}
