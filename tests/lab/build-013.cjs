const path = require("node:path");
const fs = require("node:fs");
const frontend = path.resolve(__dirname, "../../frontend");
const esbuild = require(require.resolve("esbuild", { paths: [frontend] }));
const files = esbuild.buildSync({
  entryPoints: [path.join(__dirname, "ui-013.jsx")],
  alias: { "@wailsio/runtime": path.join(__dirname, "mock-013.js") },
  nodePaths: [path.join(frontend, "node_modules")],
  jsx: "automatic", minify: true, bundle: true, write: false, outfile: "ui.js",
  loader: { ".woff2": "dataurl" },
}).outputFiles;
const asset = ext => files.find(f => f.path.endsWith(ext)).text;
fs.writeFileSync(process.argv[2], `<!DOCTYPE html><meta charset="utf-8">
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; connect-src 'self'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; font-src data:; img-src data:">
<style>${asset(".css")}</style><div id="root"></div><script>${asset(".js")}</script>`);
