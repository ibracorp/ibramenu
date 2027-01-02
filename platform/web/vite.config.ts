import react from "@vitejs/plugin-react";
import { defineConfig } from "vitest/config";

export default defineConfig({
  plugins: [react()],
  build: { assetsInlineLimit: 0 },
  // During development, the Go server answers the API.
  server: { proxy: { "/api": "http://127.0.0.1:8090" } },
  // css: the tests of the style sheet read it as text, which is empty without this.
  test: { environment: "jsdom", setupFiles: "./src/testSetup.ts", css: true },
});
