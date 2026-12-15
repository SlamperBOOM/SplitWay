import test from "node:test";
import assert from "node:assert/strict";

globalThis.document = { documentElement: {} };
const { errorText, setLanguage, t } = await import("./src/i18n.ts");

test("old records and service errors use the current language without raw details", () => {
  for (const lang of ["ru", "en"]) {
    setLanguage(lang);
    const legacy = msg => errorText("SUBSCRIPTION_FETCH_FAILED", msg);
    assert.equal(legacy("the subscription holds no share links (Clash and sing-box formats are not supported)"), t("err.SUBSCRIPTION_EMPTY"));
    assert.equal(legacy("the server answered HTTP 403"), t("err.SUBSCRIPTION_ACCESS"));
    assert.equal(legacy("https://example.org/secret"), t("err.SUBSCRIPTION_FETCH_FAILED"));
    assert.equal(errorText("SUBSCRIPTION_EXPIRED", "Update failed: secret"), t("err.SUBSCRIPTION_EXPIRED"));
    assert.match(t("err.SUBSCRIPTION_EXPIRED"), lang === "ru" ? /^Срок/ : /^Subscription/);
  }
});

test("mock subscription failures and successful retry", async () => {
  for (const scene of ["legacy", "stale", "403", "tls", "expired"]) {
    globalThis.location = { search: "?state=Disconnected&subError=" + scene };
    const { Call } = await import("./src/dev/wails-mock.ts?" + scene);
    const sub = (await Call.ByName("Subscriptions"))[1];
    assert.ok(sub.lastError);
    if (scene === "stale") assert.ok(sub.usage.expire < Date.now() / 1000);
    if (scene === "tls") assert.ok(sub.tlsChange);
    if (scene === "expired" || scene === "403") {
      await assert.rejects(Call.ByName("AddSubscription", "https://example.org/fail"),
        scene === "expired" ? /SUBSCRIPTION_EXPIRED/ : /HTTP 403/);
    }
    const updated = await Call.ByName(scene === "tls" ? "ConfirmSubscriptionTLS" : "RefreshSubscription", sub.id);
    assert.ok(!updated.lastError && !updated.lastErrorCode && !updated.tlsChange);
  }
});
