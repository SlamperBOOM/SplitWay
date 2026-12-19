// npm run demo:updates. Never put this build in frontend/dist (embedded by Go).
import { mkdir, readFile, writeFile } from "node:fs/promises";
import { fileURLToPath } from "node:url";
import { build } from "vite";

const root = fileURLToPath(new URL(".", import.meta.url));
const { output } = await build({
  root,
  mode: "mock",
  // The host chooses only predefined scenarios. Ignore the file's URL parameters.
  define: { "location.search": "document.documentElement.dataset.scene" },
  build: {
    write: false,
    modulePreload: false,
    assetsInlineLimit: 100000,
    rollupOptions: { input: fileURLToPath(new URL("src/dev/update-demo.ts", import.meta.url)) },
  },
});
const app = output.find(part => part.type === "chunk" && part.isEntry);
const css = output.find(part => part.fileName.endsWith(".css"));
const modules = Object.keys(app.modules);
if (output.length !== 2 || !css || !modules.some(path => path.endsWith("/dev/wails-mock.ts")) ||
    modules.some(path => path.includes("/@wailsio/runtime/"))) {
  throw new Error("Expected an isolated mock with one inline JS and CSS bundle");
}
const template = await readFile(new URL("demo-updates.html", import.meta.url), "utf8");
const icon = await readFile(new URL("../tools/mkicon/app.svg", import.meta.url), "utf8");
const contents = '<style>' + css.source + '</style><div id="root"></div><script type="module">' +
  app.code.replace(/<\/script/gi, "<\\/script") + '</script>';
const html = template
  .replace("<!--app-icon-->", () => icon)
  .replace("/*app-bundle*/null", () => JSON.stringify(contents).replaceAll("<", "\\u003c"));
const destination = new URL("../build/bin/SplitWay-Demo.html", import.meta.url);
await mkdir(new URL(".", destination), { recursive: true });
await writeFile(destination, html);
console.log(fileURLToPath(destination));
