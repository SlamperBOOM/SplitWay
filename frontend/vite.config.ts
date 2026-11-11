import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";

export default defineConfig({
  plugins: [react()],
  // dist/.gitkeep must survive builds so `go vet ./...` works on a clean checkout;
  // the build script clears dist/assets instead.
  build: { outDir: "dist", emptyOutDir: false },
});
