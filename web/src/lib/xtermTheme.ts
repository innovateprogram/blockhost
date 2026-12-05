export function xtermTheme(theme: "dark" | "light"): Record<string, string> {
  const css = getComputedStyle(document.documentElement);
  const v = (n: string) => css.getPropertyValue(n).trim();
  const dark = theme === "dark";
  return {
    background: v("--terminal-bg"),
    foreground: v("--text"),
    cursor: v("--accent"),
    cursorAccent: v("--terminal-bg"),
    selectionBackground: v("--accent"),
    selectionForeground: v("--accent-text"),
    green: dark ? "#5fae3e" : "#3d7f22",
    brightGreen: dark ? "#7fcf5c" : "#4e9a2f",
    yellow: dark ? "#d9a62e" : "#9a6f0a",
    brightYellow: dark ? "#e8c15c" : "#a87d12",
    red: dark ? "#e05a52" : "#b3322b",
    brightRed: dark ? "#f07a72" : "#c8423b",
    blue: dark ? "#4a90d9" : "#2f6fb8",
    brightBlue: dark ? "#6aaaf0" : "#3b7fcc",
    magenta: dark ? "#c27bd6" : "#8a3fa0",
    brightMagenta: dark ? "#d79ae6" : "#9b4fb2",
    cyan: dark ? "#4fb8b0" : "#1f7f78",
    brightCyan: dark ? "#72d0c8" : "#2a948c",
    white: dark ? "#d0d0d0" : "#3a3a3a",
    brightWhite: dark ? "#ffffff" : "#1a1a1a",
    black: dark ? "#2e2e2e" : "#6b6b67",
    brightBlack: dark ? "#6b6b6b" : "#8a8a8a",
  };
}
