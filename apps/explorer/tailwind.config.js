/** @type {import('tailwindcss').Config} */
export default {
  content: ["./index.html", "./src/**/*.{js,ts,jsx,tsx}"],
  theme: {
    extend: {
      colors: {
        fractal: {
          300: "var(--branch-hover)",
          400: "var(--branch-link)",
          500: "var(--branch-link)",
          600: "#f34724",
        },
      },
      textColor: {
        primary: "var(--color-primary)",
        secondary: "var(--color-secondary)",
        muted: "var(--color-muted)",
      },
      backgroundColor: {
        base: "var(--color-bg)",
        surface: "var(--color-surface)",
        "surface-alt": "var(--color-surface-alt)",
        hover: "var(--color-hover)",
        skeleton: "var(--color-skeleton)",
      },
      borderColor: {
        border: "var(--color-border)",
        "border-hover": "var(--color-border-hover)",
      },
    },
  },
  plugins: [],
};
