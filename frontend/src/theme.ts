export type Theme = "system" | "light" | "dark";

const systemDark = window.matchMedia("(prefers-color-scheme: dark)");
let preference: Theme = "system";

try {
  const saved = localStorage.getItem("theme");
  if (saved === "light" || saved === "dark") preference = saved;
} catch {
  // Storage may be disabled in the webview.
}

function applyTheme() {
  const dark = preference === "system" ? systemDark.matches : preference === "dark";
  document.documentElement.dataset.theme = dark ? "dark" : "light";
}

applyTheme();
systemDark.addEventListener("change", applyTheme);

export function getTheme() {
  return preference;
}

export function setTheme(theme: Theme) {
  preference = theme;
  applyTheme();
  try {
    localStorage.setItem("theme", theme);
  } catch {
    // Keep the selection for the current session.
  }
}
