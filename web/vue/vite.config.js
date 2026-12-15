import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'
import { copyFile } from 'node:fs/promises'
import { resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

export default defineConfig(({ command }) => ({
  plugins: [vue(), {
    name: 'gocron-license-distribution',
    apply: 'build',
    async writeBundle ({ dir }) {
      const root = fileURLToPath(new URL('../../', import.meta.url))
      for (const [src, dest] of [['LICENSE', 'LICENSE.txt'], ['NOTICE', 'NOTICE.txt'], ['docs/licenses/npm/NOTICES.txt', 'THIRD-PARTY-NOTICES.txt']]) {
        await copyFile(resolve(root, src), resolve(dir, dest))
      }
    }
  }],
  // Go serves index.html at the root and mounts the generated files at /public.
  base: command === 'build' ? '/public/' : '/',
  build: {
    assetsDir: 'static'
  },
  server: {
    port: 8080,
    proxy: {
      '/api': 'http://localhost:5920'
    }
  }
}))
