import { defineConfig, loadEnv } from 'vite';
import react from '@vitejs/plugin-react';

export default defineConfig(({ mode }) => {
  const env = loadEnv(mode, '../.local', 'MCRUN_DEV_');
  const hmrHost = env.MCRUN_DEV_HMR_HOST;

  return {
    plugins: [react()],
    server: {
      host: env.MCRUN_DEV_HOST || '127.0.0.1',
      port: 5173,
      allowedHosts: hmrHost ? [hmrHost] : undefined,
      hmr: hmrHost ? { host: hmrHost } : undefined,
      proxy: {
        '/api': {
          target: 'http://127.0.0.1:8080',
          // Player packs use the dashboard hostname for the multiplayer entry.
          changeOrigin: false,
          rewrite: (path) => path.replace(/^\/api/, ''),
        },
      },
    },
  };
});
