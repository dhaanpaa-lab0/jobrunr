import {defineConfig} from 'vite'
import vue from '@vitejs/plugin-vue'

export default defineConfig({
    plugins: [vue()],
    server: {
        proxy: {
            '/api': {
                target: 'http://localhost:8089',
                changeOrigin: true,
                ws: true
            }
        }
    },
    build: {
        // Ensure CSS is properly extracted
        cssCodeSplit: true,
        // Generate source maps for debugging
        sourcemap: true
    }
})