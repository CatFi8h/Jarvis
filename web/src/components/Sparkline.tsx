// Sparkline: tiny SVG step line of total free seats (no ECharts — cards stay light).
export function Sparkline({
  values,
  label,
  className,
}: {
  values: number[];
  label: string;
  className?: string;
}) {
  if (values.length < 2) return null;
  const w = 96;
  const h = 24;
  const max = Math.max(1, ...values);
  const step = w / (values.length - 1);
  let d = "";
  values.forEach((v, i) => {
    const x = i * step;
    const y = h - (v / max) * (h - 2) - 1;
    d += i === 0 ? `M0 ${y}` : `H${x} V${y}`;
  });
  return (
    <svg viewBox={`0 0 ${w} ${h}`} width={w} height={h} role="img" aria-label={label} className={className}>
      <path d={d} fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinejoin="round" />
    </svg>
  );
}
