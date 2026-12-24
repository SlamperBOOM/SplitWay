// Extract calls from the shared desktop source, including multiline calls
// and nested generic arguments. The guest checks these against the Go bridge.
import { readFileSync } from "node:fs";
import { createRequire } from "node:module";
const ui = new URL("../../../frontend/", import.meta.url);
const ts = createRequire(new URL("package.json", ui))("typescript");
const source = ts.createSourceFile("api.ts", readFileSync(new URL("src/api.ts", ui), "utf8"), ts.ScriptTarget.Latest);
const bindings = Object.create(null);
function visit(node) {
  if (ts.isCallExpression(node) && ts.isIdentifier(node.expression) && node.expression.text === "call") {
    const [method, ...args] = node.arguments;
    if (!ts.isStringLiteral(method) || args.some(ts.isSpreadElement)) throw Error("nonliteral Wails call");
    const shape = { inputs: args.length, result: node.typeArguments?.[0]?.kind !== ts.SyntaxKind.VoidKeyword };
    const previous = bindings[method.text];
    if (previous && JSON.stringify(previous) !== JSON.stringify(shape)) throw Error("inconsistent call " + method.text);
    bindings[method.text] = shape;
  }
  ts.forEachChild(node, visit);
}
visit(source);
if (Object.keys(bindings).length < 70) throw Error("incomplete desktop bridge");
process.stdout.write(JSON.stringify(bindings) + "\n");
