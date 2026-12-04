/** @type {import('tailwindcss').Config} */
export default {
  content: ['./index.html', './src/**/*.{vue,ts}'],
  theme: {
    extend: {
      colors: {
        canvas: '#F6F8FB',
        surface: '#FFFFFF',
        line: '#E6EDF7',
        ink: {
          DEFAULT: '#0F172A',
          soft: '#475569',
          mute: '#94A3B8',
        },
        brand: {
          DEFAULT: '#2B6CF6',
          deep: '#1E4FD8',
          soft: '#EEF3FA',
          teal: '#0EA5A4',
        },
        up: '#D93F3F',
        down: '#12A150',
        warn: '#F59E0B',
      },
      fontFamily: {
        sans: [
          'system-ui',
          '-apple-system',
          '"Segoe UI"',
          '"Microsoft YaHei"',
          '"PingFang SC"',
          'sans-serif',
        ],
        mono: ['ui-monospace', 'SFMono-Regular', '"JetBrains Mono"', 'Consolas', 'monospace'],
      },
      borderRadius: {
        card: '14px',
      },
      boxShadow: {
        card: '0 1px 2px rgba(15,23,42,.04), 0 8px 24px -16px rgba(15,23,42,.12)',
        lift: '0 2px 6px rgba(15,23,42,.06), 0 20px 40px -28px rgba(15,23,42,.28)',
      },
      keyframes: {
        'fade-rise': {
          from: { opacity: '0', transform: 'translateY(8px)' },
          to: { opacity: '1', transform: 'translateY(0)' },
        },
      },
      animation: {
        'fade-rise': 'fade-rise .4s cubic-bezier(.22,.61,.36,1) both',
      },
    },
  },
  plugins: [],
}
