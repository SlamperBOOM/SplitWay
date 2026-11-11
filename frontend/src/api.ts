// Typed wrapper over the Go bridge (cmd/vpnui/service.go). Every call is a typed request the
// privileged service validates; the GUI never touches secrets beyond sending import content.
import { Call, Events } from "@wailsio/runtime";

export type Protocol = "amneziawg" | "openvpn";
export type State = "Disconnected" | "Connecting" | "Connected" | "Reconnecting" | "Failed";

export interface Profile {
  id: string;
  name: string;
  protocol: Protocol;
  policyId: string;
  killSwitch: boolean;
  createdAt: string;
  updatedAt: string;
}

export interface ErrorInfo {
  code: string;
  message: string;
}

export interface Status {
  state: State;
  profileId?: string;
  startedAt?: string;
  bytesUp: number;
  bytesDown: number;
  attempt: number;
  lastError?: ErrorInfo;
}

export interface Link {
  up: boolean;
  reason?: string;
}

const call = <T>(method: string, ...args: unknown[]): Promise<T> => Call.ByName(`main.VPN.${method}`, ...args) as Promise<T>;

export const api = {
  link: () => call<Link>("Link"),
  listProfiles: async () => (await call<Profile[] | null>("ListProfiles")) ?? [],
  importProfile: (content: string, sourceName: string) => call<Profile>("ImportProfile", content, sourceName),
  updateProfile: (id: string, name: string, killSwitch: boolean) => call<Profile>("UpdateProfile", id, name, killSwitch),
  deleteProfile: (id: string) => call<void>("DeleteProfile", id),
  connect: (id: string) => call<void>("Connect", id),
  disconnect: () => call<void>("Disconnect"),
  status: () => call<Status>("Status"),
  startService: () => call<void>("StartService"),
};

/** Subscribes to a service event; returns the unsubscribe function. */
export function on<T>(name: "session.state" | "session.traffic" | "service.link", fn: (data: T) => void): () => void {
  return Events.On(name, (e: { data: unknown }) => fn(e.data as T));
}

/** Strips the "CODE: " prefix the bridge errors carry, for display. */
export function message(err: unknown): string {
  const text = err instanceof Error ? err.message : String(err);
  return text.replace(/^[A-Z_]+: /, "");
}

export function formatBytes(n: number): string {
  const units = ["B", "KB", "MB", "GB", "TB"];
  let i = 0;
  while (n >= 1024 && i < units.length - 1) {
    n /= 1024;
    i++;
  }
  return `${n.toFixed(i === 0 ? 0 : 1)} ${units[i]}`;
}
