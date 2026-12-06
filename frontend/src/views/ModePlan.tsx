import { useLayoutEffect, useRef, useState } from "react";
import type { Mode } from "../api";
import { t } from "../i18n";
import { clip, NOTE_FONT } from "./TrackPlan";

// The plan of one policy mode: which track carries everything else (heavy, the points set for
// it) and which carries the listed rules (ticks). The Rules screen's levers redraw it.
interface Props {
  mode: Mode;
  ruleCount: number; // rules in the list the mode uses
  listName: string;
  localNetwork: boolean;
}

const H = 156;
const MID = 78;
const VY = 38;
const DY = 118;
const SX = 118; // the points
const GAP_T = 0.22;

type Pt = [number, number];
const lerp = (a: Pt, b: Pt, t: number): Pt => [a[0] + (b[0] - a[0]) * t, a[1] + (b[1] - a[1]) * t];
const curve = (y: number, t: number) => {
  const p: Pt[] = [
    [SX, MID],
    [SX + 42, MID],
    [SX + 46, y],
    [SX + 88, y],
  ];
  const [a, b, c] = [lerp(p[0], p[1], t), lerp(p[1], p[2], t), lerp(p[2], p[3], t)];
  const [d, e] = [lerp(a, b, t), lerp(b, c, t)];
  const f = lerp(d, e, t);
  const n = (q: Pt) => `${q[0].toFixed(1)} ${q[1].toFixed(1)}`;
  return `M${n(f)} C${n(e)} ${n(c)} ${n(p[3])}`;
};

export function modeNotes(mode: Mode, ruleCount: number, listName: string, localNetwork: boolean) {
  const rules = `${t("count.rules", { n: ruleCount })} · ${listName}`;
  const local = localNetwork ? t("plan.plusLocal") : "";
  if (mode === "whitelist") return { vpn: ruleCount ? rules : t("plan.noRulesVpn"), direct: `${t("plan.everythingElse")}${local}` };
  if (mode === "off") return { vpn: t("plan.everything"), direct: localNetwork ? t("plan.localOnly") : t("plan.nothing") };
  return { vpn: t("plan.everythingElse"), direct: `${rules}${local}` };
}

export function ModePlan({ mode, ruleCount, listName, localNetwork }: Props) {
  const box = useRef<HTMLDivElement>(null);
  const [w, setW] = useState(600);
  useLayoutEffect(() => {
    const el = box.current;
    if (!el) return;
    const ro = new ResizeObserver(([e]) => setW(Math.max(420, Math.round(e.contentRect.width))));
    ro.observe(el);
    return () => ro.disconnect();
  }, []);

  const END = w - Math.round(Math.min(250, Math.max(180, w * 0.39)));
  const notes = modeNotes(mode, ruleCount, listName, localNetwork);
  const vpnHeavy = mode !== "whitelist";
  const listed = mode === "blacklist" ? "direct" : mode === "whitelist" ? "vpn" : null;
  const directIdle = mode === "off" && !localNetwork;

  const ticks = (y: number) => {
    const n = Math.min(ruleCount, 5);
    if (n === 0) return null;
    const a = SX + 130;
    const b = END - 28;
    return Array.from({ length: n }, (_, i) => {
      const x = n === 1 ? (a + b) / 2 : a + ((b - a) * i) / (n - 1);
      return <line key={i} className="tick" x1={x} x2={x} y1={y - 9} y2={y + 9} />;
    });
  };

  const track = (which: "vpn" | "direct", y: number) => {
    const heavy = which === "vpn" ? vpnHeavy : !vpnHeavy;
    const look = which === "vpn" ? "go" : directIdle ? "idle" : "ink";
    return (
      <g className={`track look-${look}${heavy ? " heavy" : ""}`}>
        <path d={`${curve(y, heavy ? 0 : GAP_T)} L${END} ${y}`} />
        {listed === which && ticks(y)}
        <circle className="lamp" cx={END + 14} cy={y} r={8} />
        <text className="t-title" x={END + 30} y={y - 1}>
          {which === "vpn" ? t("plan.vpn") : t("plan.direct")}
        </text>
        <text className="t-note" x={END + 30} y={y + 16}>
          {clip(notes[which], w - END - 34, NOTE_FONT)}
          <title>{notes[which]}</title>
        </text>
      </g>
    );
  };

  return (
    <div className="mode-plan" ref={box}>
      <svg width={w} height={H} viewBox={`0 0 ${w} ${H}`} aria-hidden="true">
        <g className="pc">
          <rect x={0} y={MID - 15} width={76} height={30} />
          <text x={38} y={MID + 4.5}>
            {t("plan.thisPC")}
          </text>
          <line x1={76} y1={MID} x2={SX} y2={MID} />
        </g>
        {track("vpn", VY)}
        {track("direct", DY)}
        <circle className="points" cx={SX} cy={MID} r={6.5} />
      </svg>
    </div>
  );
}
