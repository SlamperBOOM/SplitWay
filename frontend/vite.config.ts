import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";

export default defineConfig(({ mode }) => ({
  plugins: [react()],
  // `vite --mode mock`: design in a browser against fake service data (src/dev/wails-mock.ts).
  resolve: mode === "mock" ? { alias: { "@wailsio/runtime": "/src/dev/wails-mock.ts" } } : {},
  // dist/.gitkeep must survive builds so `go vet ./...` works on a clean checkout;
  // the build script clears dist/assets instead.
  build: { outDir: "dist", emptyOutDir: false },
}));
