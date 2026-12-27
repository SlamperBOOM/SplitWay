import type { SessionState, Status, Traffic } from "./api";

export const WINDOW = 300; // at most five minutes of one-second events
const STALE_MS = 3000;

export type Sample = { down: number; up: number }; // bytes per second
export interface History {
  last?: Traffic;
  samples: Sample[];
}

// A snapshot may already be old when the window opens. Duplicate timestamps
// must not extend the lifetime of a reading.
export function sampleLifetime(reading: Traffic, now: number): number {
  if (!reading.trafficEpoch) return 0;
  if (reading.trafficState === "waiting") return STALE_MS;
  if (reading.trafficState !== "available" || !reading.sampledAt) return 0;
  const age = now - Date.parse(reading.sampledAt);
  return Number.isFinite(age) ? Math.max(0, STALE_MS - Math.max(0, age)) : 0;
}

export function appendTraffic(history: History, next: Traffic): History {
  if (next.trafficEpoch && (next.trafficState !== "available" || !next.sampledAt)) return { samples: [] };
  const last = history.last;
  const first = { last: next, samples: [] };
  if (!last || next.trafficEpoch !== last.trafficEpoch) return first;

  // AmneziaWG and OpenVPN provide one event per second without timestamps.
  let seconds = 1;
  if (next.trafficEpoch) {
    if (!next.sampledAt || !last.sampledAt) return first;
    const ms = Date.parse(next.sampledAt) - Date.parse(last.sampledAt);
    if (ms <= 0) return history;
    if (!Number.isFinite(ms) || ms >= STALE_MS) return first;
    seconds = ms / 1000;
  }
  if (next.bytesUp < last.bytesUp || next.bytesDown < last.bytesDown) return first;
  const rate = { up: (next.bytesUp - last.bytesUp) / seconds, down: (next.bytesDown - last.bytesDown) / seconds };
  return { last: next, samples: [...history.samples.slice(1 - WINDOW), rate] };
}

function withTraffic(status: Status, reading: Traffic): Status {
  if (status.state !== "Connected" || status.trafficEpoch !== reading.trafficEpoch) return status;
  if (status.sampledAt && reading.sampledAt && Date.parse(reading.sampledAt) <= Date.parse(status.sampledAt)) return status;
  return { ...status, ...reading, sampledAt: reading.sampledAt };
}

export const idle: Status = { state: "Disconnected", bytesUp: 0, bytesDown: 0, attempt: 0 };

// The event stream can overtake a status request, even on first opening the
// window. Keep one pending sample until the snapshot identifies its epoch.
export class SessionFeed {
  private version = 0;
  private current?: Status;
  private latest?: Traffic;
  private publish: (status: Status) => void;

  constructor(publish: (status: Status) => void) {
    this.publish = publish;
  }

  reset() {
    this.version++;
    this.latest = undefined;
    this.current = undefined;
    this.publish(idle);
  }

  state(event: SessionState) {
    this.version++;
    this.latest = undefined;
    const { error, ...state } = event;
    const previousError = this.current?.profileId === state.profileId ? this.current?.lastError : undefined;
    this.current = { ...idle, ...state, lastError: error ?? previousError };
    this.publish(this.current);
  }

  traffic(reading: Traffic) {
    if (!this.current) {
      this.latest = reading;
      return;
    }
    const next = withTraffic(this.current, reading);
    if (this.current === next) return;
    this.latest = reading;
    this.current = next;
    this.publish(next);
  }

  async refresh(read: () => Promise<Status>) {
    const version = ++this.version;
    const before = this.current && this.latest;
    const status = await read();
    if (version !== this.version) return;
    if (this.current?.trafficEpoch && status.trafficEpoch && this.current.trafficEpoch !== status.trafficEpoch) return;
    if (this.current?.sampledAt && status.sampledAt && Date.parse(this.current.sampledAt) > Date.parse(status.sampledAt)) {
      this.current = { ...this.current, startedAt: status.startedAt ?? this.current.startedAt };
    } else {
      this.current = this.latest && this.latest !== before ? withTraffic(status, this.latest) : status;
    }
    this.publish(this.current);
  }
}
