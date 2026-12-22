import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'
import { tanstackRouter } from '@tanstack/router-plugin/vite'
import tailwindcss from '@tailwindcss/vite'
import { paraglideVitePlugin } from '@inlang/paraglide-js'
import { createRequire } from 'node:module'
import path from 'node:path'

const require = createRequire(import.meta.url)
const packageDir = (name: string) => path.dirname(require.resolve(`${name}/package.json`))
const flagIcons = packageDir('flag-icons')
const brand = packageDir('@fidraq/brand')
const proto = packageDir('@fidraq/proto')
const fonts = ['@fontsource-variable/ibm-plex-sans', '@fontsource/ibm-plex-sans-arabic', '@fontsource/ibm-plex-mono'].map((name) => path.dirname(createRequire(`${brand}/package.json`).resolve(`${name}/package.json`)))

export default defineConfig({
  plugins: [
    paraglideVitePlugin({
      project: './project.inlang',
      outdir: './src/paraglide',
      emitTsDeclarations: true,
      strategy: ['cookie', 'preferredLanguage', 'baseLocale']
    }),
    tailwindcss(),
    tanstackRouter({
      target: 'react',
      autoCodeSplitting: true,
    }),
    react(),
  ],
  server: {
    fs: { allow: [import.meta.dirname, flagIcons, brand, proto, ...fonts, `${import.meta.dirname}/../docs/agent-prompt.md`] },
    proxy: {
      "/api": { target: process.env.KHAZINA_URL ?? "http://localhost:8080", changeOrigin: false },
    },
  },
  resolve: {
    alias: {
      "@": `${import.meta.dirname}/src`,
      "@flag-icons": flagIcons,
    },
  },
})
