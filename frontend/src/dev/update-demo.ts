// Entry point for the standalone demo only. All calls stay in the local mock.
import "../main";
import { Events } from "./wails-mock";

Events.On("mock.release", () => parent.postMessage("release", "*"));
Events.On("mock.repository", () => parent.postMessage("repository", "*"));
Events.On("mock.dismiss", ({ data }) => parent.postMessage(data ? "phase:skip" : "phase:later", "*"));
Events.On("release.progress", ({ data }) => {
  const { phase } = data as { phase: string };
  parent.postMessage("phase:" + phase, "*");
});

// The Settings tab is mounted asynchronously, including on short screens.
if (new URLSearchParams(document.documentElement.dataset.scene).get("tab") === "settings") {
  const observer = new MutationObserver(() => {
    const target = document.querySelector("#panel-settings:not([hidden]) #set-auto-download");
    if (!target) return;
    observer.disconnect();
    document.getElementById("set-updates")?.scrollIntoView({ block: "start" });
  });
  observer.observe(document.body, { childList: true, subtree: true, attributes: true, attributeFilter: ["hidden"] });
}
