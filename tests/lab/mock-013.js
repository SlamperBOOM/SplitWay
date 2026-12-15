// Wails boundary only. No real service, URLs or browser network requests.
const listeners = new Set();
export const Events = {
  On(name, cb) {
    if (name === "subscription.updated") listeners.add(cb);
    return () => listeners.delete(cb);
  },
};

let record = {
  id: "fixture", title: "Mock provider", profileIds: [], intervalHours: 24,
  lastFetch: "2023-10-01T00:00:00Z", lastAttempt: "2024-01-01T00:00:00Z",
  usage: { upload: 0, download: 0, total: 0, expire: 1700000000 },
  lastError: "the subscription holds no share links (Clash and sing-box formats are not supported)",
};

export function publish(lastError, lastErrorCode, tlsChange) {
  record = { ...record, lastError, lastErrorCode, tlsChange };
  listeners.forEach(cb => cb({ data: { id: record.id } }));
}

let attempts = 0;
export const Call = {
  async ByName(method, arg) {
    switch (method) {
      case "main.VPN.Subscriptions": return [record];
      case "main.VPN.ListPolicies": return [];
      case "main.VPN.AddSubscription":
        if (arg !== "https://example.invalid/mock") throw Error("wrong input");
        throw Error("SUBSCRIPTION_EXPIRED: private-detail");
      case "main.VPN.RefreshSubscription":
        if (arg !== record.id) throw Error("wrong id");
        if (++attempts === 1) {
          publish("the server answered HTTP 403", "SUBSCRIPTION_ACCESS");
          throw Error("SUBSCRIPTION_ACCESS: private-detail");
        }
        publish();
        return record;
      default: throw Error("unexpected call");
    }
  },
};
