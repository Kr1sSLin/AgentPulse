/** @type {import('tailwindcss').Config} */
module.exports = {
  darkMode: 'class',
  content: ['./index.html', './src/**/*.{ts,tsx}'],
  theme: {
    extend: {
      fontFamily: {
        sans: ['Inter', 'ui-sans-serif', 'system-ui', '-apple-system', 'BlinkMacSystemFont', 'Segoe UI', 'sans-serif'],
        mono: ['JetBrains Mono', 'Fira Code', 'ui-monospace', 'SFMono-Regular', 'Menlo', 'Consolas', 'monospace'],
      },
      colors: {
        pulse: {
          50: '#eef9ff',
          100: '#d8f1ff',
          200: '#bae7ff',
          300: '#8ad9ff',
          400: '#52c2ff',
          500: '#29a3ff',
          600: '#1285f5',
          700: '#0b6ce1',
          800: '#1057b6',
          900: '#134b8f',
        },
      },
    },
  },
  plugins: [],
};
