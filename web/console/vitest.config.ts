import { defineConfig } from "vitest/config";

export default defineConfig({
  test: {
    environment: "jsdom",
    include: ["test/**/*.test.ts"],
    restoreMocks: true,
    unstubGlobals: true,
    // The theme test reads the stylesheet sources as text; by default Vitest blanks CSS modules.
    css: { include: [/src\/styles\/.*\.css/] },
  },
});
