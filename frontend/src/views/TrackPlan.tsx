import { useEffect, useLayoutEffect, useRef, useState } from "react";
import type { Explanation } from "../api";

// One checked target, placed on the track its explanation says it takes.
export interface Station {
  id: number;
  value: string;
  kind: "domain" | "ip" | "app";
  result: Explanation;
}

export type TrackLook = "go" | "wait" | "blocked" | "idle" | "ink";

export interface Track {
  title: string;
  note: string;
  look: TrackLook;
  heavy: boolean; // carries the default route ("everything else")
}

interface Props {
  vpn: Track;
  direct: Track;
  pointsTo: "vpn" | "direct";
  stations: Station[];
  selected?: number;
  onSelect: (id: number) => void;
}

const H = 292;
const MID = 146;
const VY = 82; // VPN track
const DY = 210; // Direct track
const SX = 156; // switch
const MIN_GAP = 118;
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

const name = (s: Station) => (s.kind === "app" ? s.value.split(/[\\/]/).pop() ?? s.value : s.value);
const caption = (s: Station) => (s.result.matchedRule ? s.result.matchedRule.value : "no rule");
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
const RULE_FONT = "12px 'Segoe UI Variable Text', 'Segoe UI', sans-serif";

export function TrackPlan({ vpn, direct, pointsTo, stations, selected, onSelect }: Props) {
  const box = useRef<HTMLDivElement>(null);
  const [w, setW] = useState(880);
  useLayoutEffect(() => {
    const el = box.current;
    if (!el) return;
    const ro = new ResizeObserver(([e]) => setW(Math.max(520, Math.round(e.contentRect.width))));
    ro.observe(el);
    return () => ro.disconnect();
  }, []);

  // Paging back through checks that no longer fit on a track; a new check shows the newest again.
  const [back, setBack] = useState({ tunnel: 0, bypass: 0 });
  useEffect(() => setBack({ tunnel: 0, bypass: 0 }), [stations.length]);

  const END = Math.round(Math.min(250, Math.max(170, w * 0.27))); // the track's lamp and title
  const x0 = SX + 120;
  const stop = w - END - 16; // labels end before the track's lamp and title
  const span = stop - x0;
  const room = Math.max(1, Math.floor(span / MIN_GAP));
  const all = (action: "tunnel" | "bypass") => stations.filter((s) => s.result.action === action);
  const lane = (action: "tunnel" | "bypass") => {
    const list = all(action);
    const end = list.length - back[action];
    return list.slice(Math.max(0, end - room), end);
  };
  const place = (list: Station[]) => {
    const gap = list.length > 1 ? Math.min(MIN_GAP * 1.6, (span - MIN_GAP) / (list.length - 1)) : 0;
    return list.map((s, i) => {
      const x = x0 + i * gap;
      return { s, x, width: Math.min(list.length > 1 ? gap - 12 : Infinity, stop - x) };
    });
  };

  const track = (t: Track, y: number, thrown: boolean) => {
    return (
      <g className={`track look-${t.look}${t.heavy ? " heavy" : ""}`}>
        <path d={`${curveFrom(y, thrown ? 0 : GAP_T)} L${w - END} ${y}`} />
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

  const station = ({ s, x, width }: { s: Station; x: number; width: number }, y: number, up: boolean) => {
    const label = name(s);
    const say = `${label}: ${s.result.action === "tunnel" ? "uses the VPN" : "goes direct"}, ${s.result.matchedRule ? `rule ${s.result.matchedRule.value}` : "no rule matches"}`;
    return (
      <g
        key={s.id}
        className={`station${selected === s.id ? " on" : ""}`}
        transform={`translate(${x} ${y})`}
        role="button"
        tabIndex={0}
        aria-label={say}
        aria-pressed={selected === s.id}
        onClick={() => onSelect(s.id)}
        onKeyDown={(e) => {
          if (e.key === "Enter" || e.key === " ") {
            e.preventDefault();
            onSelect(s.id);
          }
        }}
      >
        <title>{say}</title>
        <rect className="hit" x={-8} y={up ? -46 : -8} width={Math.max(60, width)} height={54} />
        <line x1={0} y1={-12} x2={0} y2={12} />
        <text className="s-name" x={-4} y={up ? -30 : 34}>
          {clip(label, width)}
        </text>
        <text className="s-rule" x={-4} y={up ? -16 : 48}>
          {clip(caption(s), width, RULE_FONT)}
        </text>
      </g>
    );
  };

  const tunnel = place(lane("tunnel"));
  const bypass = place(lane("bypass"));
  // "+N" pages to earlier checks on the track and wraps back to the newest.
  const more = (action: "tunnel" | "bypass", shown: number, y: number) => {
    const total = all(action).length;
    const n = total - shown;
    if (n <= 0) return null;
    const label = `${n} more ${n === 1 ? "check" : "checks"} on the ${action === "tunnel" ? "VPN" : "Direct"} track. Show ${back[action] + room >= total ? "the newest" : "earlier ones"}.`;
    const page = () => setBack((b) => ({ ...b, [action]: b[action] + room >= total ? 0 : b[action] + room }));
    return (
      <g
        className="s-more"
        role="button"
        tabIndex={0}
        aria-label={label}
        onClick={page}
        onKeyDown={(e) => {
          if (e.key === "Enter" || e.key === " ") {
            e.preventDefault();
            page();
          }
        }}
      >
        <title>{label}</title>
        <rect className="hit" x={x0 - 46} y={y - 14} width={36} height={24} />
        <text x={x0 - 14} y={y + 4} textAnchor="end">
          +{n}
        </text>
      </g>
    );
  };

  return (
    <div className="plan" ref={box}>
      <p className="sr-only">
        {`VPN track: ${vpn.note}. Direct track: ${direct.note}. The points are set for ${pointsTo === "vpn" ? "the VPN" : "Direct"}.`}
      </p>
      <svg width={w} height={H} viewBox={`0 0 ${w} ${H}`} role="group" aria-label="Where traffic goes">
        <g className="pc" aria-hidden="true">
          <rect x={0} y={MID - 18} width={92} height={36} />
          <text x={46} y={MID + 5}>
            This PC
          </text>
          <line x1={92} y1={MID} x2={SX} y2={MID} />
        </g>
        <g aria-hidden="true">
          {track(vpn, VY, pointsTo === "vpn")}
          {track(direct, DY, pointsTo === "direct")}
        </g>
        <circle className="points" cx={SX} cy={MID} r={7} aria-hidden="true" />
        {more("tunnel", tunnel.length, VY - 22)}
        {more("bypass", bypass.length, DY + 30)}
        {tunnel.map((p) => station(p, VY, true))}
        {bypass.map((p) => station(p, DY, false))}
        {stations.length === 0 && (
          <text className="empty" x={x0} y={MID + 5}>
            Check a site or app below to see its track.
          </text>
        )}
      </svg>
    </div>
  );
}
