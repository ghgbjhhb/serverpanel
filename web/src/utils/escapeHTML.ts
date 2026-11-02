/** Escape untrusted data before embedding it into ECharts HTML tooltip markup. */
export function escapeHTML(value: unknown): string {
  return String(value ?? "").replace(/[&<>"']/g, ch => {
    switch (ch) {
      case "&": return "&amp;";
      case "<": return "&lt;";
      case ">": return "&gt;";
      case '"': return "&quot;";
      case "'": return "&#39;";
      default: return ch;
    }
  });
}
