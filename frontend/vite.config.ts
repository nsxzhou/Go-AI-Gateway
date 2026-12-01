import { defineConfig, loadEnv } from "vite";
import react from "@vitejs/plugin-react";
import tailwindcss from "@tailwindcss/vite";

const proxyPrefixes = ["/v1", "/admin/v1", "/metrics", "/healthz", "/readyz"] as const;

export default defineConfig(({ mode }) => {
  const env = loadEnv(mode, process.cwd(), "");
  const target = env.VITE_API_TARGET || "http://127.0.0.1:8080";

  const proxy = Object.fromEntries(
    proxyPrefixes.map((prefix) => [
      prefix,
      {
        target,
        changeOrigin: true,
      },
    ]),
  );

  return {
    plugins: [react(), tailwindcss()],
    build: {
      // Lazy-loaded dashboard ECharts chunk (echarts/core + bar/line/canvas) is ~533 kB (~180 kB gzip).
      chunkSizeWarningLimit: 600,
    },
    server: {
      port: 5173,
      strictPort: true,
      proxy,
    },
  };
});
