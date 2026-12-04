import babel from "@rolldown/plugin-babel";
import react, { reactCompilerPreset } from "@vitejs/plugin-react";
import { defineConfig } from "vitest/config";

// The Go server, which serves the API during `npm run dev`.
const goServer = "http://localhost:47813";

export default defineConfig(({ mode }) => ({
  plugins: [
    react(),
    // Tests run on plain source so coverage measures our code, not the
    // compiler's cache branches. Build and dev still compile; ESLint's
    // react-hooks rules still check compiler compatibility.
    ...(mode === "test" ? [] : [babel({ presets: [reactCompilerPreset()] })]),
  ],
  server: {
    port: 47814,
    strictPort: true,
    proxy: {
      "/api": goServer,
      "/healthz": goServer,
    },
  },
  test: {
    environment: "jsdom",
    setupFiles: ["./src/test-setup.ts"],
    coverage: {
      include: ["src/**/*.{ts,tsx}"],
      exclude: ["src/main.tsx", "src/test-setup.ts"],
      thresholds: { lines: 95, statements: 95, functions: 95, branches: 95 },
    },
  },
}));
