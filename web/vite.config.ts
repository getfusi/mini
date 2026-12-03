import { defineConfig } from "vitest/config";

// index.html is hand-written and served by Go, so the build emits fixed names it can link.
export default defineConfig({
  build: {
    outDir: "../internal/configui/dist",
    emptyOutDir: true,
    copyPublicDir: false,
    license: { fileName: "LICENSES.md" },
    rolldownOptions: {
      input: "src/main.tsx",
      output: { entryFileNames: "app.js", assetFileNames: "app[extname]" },
    },
  },
  test: {
    include: ["src/**/*.test.{js,ts,tsx}"],
    environment: "happy-dom",
    setupFiles: ["src/testing/setup.ts"],
    restoreMocks: true,
  },
});
