import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";

// Development should stay local even when a desktop build points to a deployed server.
const devServer = "http://localhost:8080";

export default defineConfig({
  plugins: [react()],
  define: {
    __XDESK_BUILD_TIME__: JSON.stringify(new Date().toISOString()),
    __XDESK_BUILD_ID__: JSON.stringify(process.env.XDESK_BUILD_ID ?? ""),
  },
  server: {
    port: 5173,
    fs: { allow: [".", "../server/internal/messages"] },
    proxy: {
      "/api": {
        target: devServer,
        changeOrigin: true,
      },
      "/ws": {
        target: devServer.replace(/^http/, "ws"),
        ws: true,
      },
    },
  },
  build: {
    outDir: "../server/internal/webui/dist",
    emptyOutDir: true,
    rollupOptions: {
      output: {
        manualChunks(id) {
          if (id.endsWith("/i18n/catalog.ts") || id.endsWith("/messages/catalog.json")) return "translations";
        },
      },
    },
  },
});
