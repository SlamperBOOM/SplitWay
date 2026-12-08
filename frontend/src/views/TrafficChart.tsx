import { useEffect, useLayoutEffect, useRef, useState, type KeyboardEvent, type PointerEvent } from "react";
import { formatBytes, on, type State } from "../api";
import { t } from "../i18n";

const WINDOW = 300; // samples kept: 5 minutes at the service's one traffic event per second
const H = 64; // plot height
const PAD = 6; // room above the top grid line for the received line's stroke

type Sample = { down: number; up: number }; // bytes in the second before the event

const rate = (n: number) => `${formatBytes(n)}${t("unit.perSecond")}`;

// The smallest 1-2-5 step, in the unit formatBytes will print, at or above n, so the top grid label reads round.
function niceMax(n: number) {
  let unit = 1;
  while (n / unit >= 1024) unit *= 1024;
  const v = n / unit;
  return ([1, 2, 5, 10, 20, 50, 100, 200, 500, 1000, 1024].find((s) => s >= v) ?? 1024) * unit;
}

const ago = (i: number, n: number) => {
  const s = n - 1 - i;
  return s === 0 ? t("chart.now") : s < 60 ? t("chart.secAgo", { s }) : t("chart.minAgo", { m: Math.floor(s / 60), s: s % 60 });
};

/** Received and sent speed over the last five minutes of this session. */
export function TrafficChart({ state, totals }: { state: State; totals?: { down: number; up: number } }) {
  const [samples, setSamples] = useState<Sample[]>([]);
  const last = useRef<{ bytesUp: number; bytesDown: number } | undefined>(undefined);
  const box = useRef<HTMLDivElement>(null);
  const [w, setW] = useState(600);
  const [hover, setHover] = useState<number>();

  useLayoutEffect(() => {
    const el = box.current;
    if (!el) return;
    const ro = new ResizeObserver(([e]) => setW(Math.max(240, Math.round(e.contentRect.width))));
    ro.observe(el);
    return () => ro.disconnect();
  }, []);

  useEffect(
    () =>
      on<{ bytesUp: number; bytesDown: number }>("session.traffic", (t) => {
        const prev = last.current;
        last.current = t;
        // Counters that go back mean a new session (a reconnect restarts them): start a new history.
        if (!prev || t.bytesUp < prev.bytesUp || t.bytesDown < prev.bytesDown) setSamples([]);
        else setSamples((h) => [...h.slice(1 - WINDOW), { down: t.bytesDown - prev.bytesDown, up: t.bytesUp - prev.bytesUp }]);
      }),
    [],
  );

  // A session that ends takes its history with it.
  useEffect(() => {
    if (state === "Disconnected" || state === "Failed" || state === "Connecting") {
      last.current = undefined;
      setSamples([]);
    }
  }, [state]);

  const live = state === "Connected" || state === "Reconnecting";
  const n = samples.length;
  const now = samples[n - 1];
  const top = niceMax(Math.max(1024, ...samples.map((s) => Math.max(s.down, s.up))));
  const x = (i: number) => w - ((n - 1 - i) / (WINDOW - 1)) * w; // newest at the right edge
  const y = (v: number) => PAD + H - (v / top) * H;
  const line = (k: keyof Sample) => samples.map((s, i) => `${i ? "L" : "M"}${x(i).toFixed(1)} ${y(s[k]).toFixed(1)}`).join("");
  const peak = Math.max(0, ...samples.map((s) => s.down));
  const shown = hover !== undefined ? samples[hover] : undefined;

  const pick = (e: PointerEvent<SVGSVGElement>) => {
    if (n < 2) return;
    const px = e.clientX - e.currentTarget.getBoundingClientRect().left;
    const i = Math.round(n - 1 - ((w - px) / w) * (WINDOW - 1));
    setHover(i >= 0 && i < n ? i : undefined);
  };

  // Keyboard reading of the history: the plot is a slider over the samples, the newest last.
  const step = (e: KeyboardEvent<SVGSVGElement>) => {
    const at = hover ?? n - 1;
    const to = { ArrowLeft: at - 1, ArrowRight: at + 1, PageUp: at - 30, PageDown: at + 30, Home: 0, End: n - 1 }[e.key];
    if (to === undefined) return;
    e.preventDefault();
    setHover(Math.min(n - 1, Math.max(0, to)));
  };
  const readable = live && n >= 2;
  const at = hover ?? n - 1;
  const spoken = readable ? t("chart.spoken", { when: ago(at, n), down: rate(samples[at].down), up: rate(samples[at].up) }) : "";

  return (
    <section className="traffic" aria-label={t("chart.speed")}>
      <div className="traffic-key">
        <span className="key key-down">
          <span className="swatch" aria-hidden="true" />
          {t("status.received")} <strong>{live && now ? rate((shown ?? now).down) : "—"}</strong>
        </span>
        {totals && <span className="key-total">{t("chart.total", { n: formatBytes(totals.down) })}</span>}
        <span className="key key-up">
          <span className="swatch" aria-hidden="true" />
          {t("status.sent")} <strong>{live && now ? rate((shown ?? now).up) : "—"}</strong>
        </span>
        {totals && <span className="key-total">{t("chart.total", { n: formatBytes(totals.up) })}</span>}
        <span className="traffic-when">{shown && hover !== undefined ? ago(hover, n) : live ? t("chart.last5") : ""}</span>
      </div>
      <div className="traffic-plot" ref={box}>
        <svg
          width={w}
          height={H + PAD + 18}
          viewBox={`0 0 ${w} ${H + PAD + 18}`}
          {...(readable
            ? {
                role: "slider",
                tabIndex: 0,
                "aria-label": t("chart.aria", { peak: rate(peak) }),
                "aria-valuemin": 0,
                "aria-valuemax": n - 1,
                "aria-valuenow": at,
                "aria-valuetext": spoken,
                onKeyDown: step,
                onFocus: () => setHover(n - 1),
                onBlur: () => setHover(undefined),
              }
            : { role: "img", "aria-label": live ? t("chart.waiting") : t("chart.appears") })}
          onPointerMove={pick}
          onPointerLeave={(e) => document.activeElement !== e.currentTarget && setHover(undefined)}
        >
          <line className="grid" x1={0} x2={w} y1={PAD} y2={PAD} />
          <line className="base" x1={0} x2={w} y1={PAD + H} y2={PAD + H} />
          {live && n >= 2 ? (
            <>
              <path className="down-area" d={`${line("down")}L${x(n - 1)} ${PAD + H}L${x(0)} ${PAD + H}Z`} />
              <path className="down-line" d={line("down")} />
              <path className="up-line" d={line("up")} />
              {hover !== undefined && <line className="cursor" x1={x(hover)} x2={x(hover)} y1={PAD} y2={PAD + H} />}
              <text className="axis" x={4} y={PAD + 13}>
                {rate(top)}
              </text>
            </>
          ) : (
            <text className="axis" x={w / 2} y={PAD + H / 2} textAnchor="middle" dominantBaseline="middle">
              {live ? t("chart.waiting") : t("chart.appears")}
            </text>
          )}
          <text className="axis" x={0} y={PAD + H + 15}>
            {t("chart.fiveMinAgo")}
          </text>
          <text className="axis" x={w} y={PAD + H + 15} textAnchor="end">
            {t("chart.now")}
          </text>
        </svg>
      </div>
    </section>
  );
}
