import { useId, type ReactNode } from 'react';

export function LtrMetric({ children, className = '' }: { children: ReactNode; className?: string }) {
  return (
    <span dir="ltr" className={`inline-block font-mono tabular-nums ${className}`}>
      {children}
    </span>
  );
}

export function SparklineSVG({
  data,
  color = '#10B981',
  width = 88,
  height = 28,
  filled = true,
}: {
  data: number[];
  color?: string;
  width?: number;
  height?: number;
  filled?: boolean;
}) {
  const gradId = useId();
  if (data.length < 2) return null;
  const max = Math.max(...data) * 1.05 || 1;
  const min = Math.min(...data) * 0.92;
  const range = max - min || 1;

  const points = data.map((val, i) => {
    const x = (i / (data.length - 1)) * width;
    const y = height - ((val - min) / range) * (height - 4) - 2;
    return `${x.toFixed(1)},${y.toFixed(1)}`;
  });

  const polyline = points.join(' ');
  const areaPath = `M 0,${height} L ${points.join(' L ')} L ${width},${height} Z`;

  return (
    <span dir="ltr" className="inline-flex shrink-0">
      <svg
        width={width}
        height={height}
        viewBox={`0 0 ${width} ${height}`}
        className="shrink-0 overflow-visible"
        aria-hidden
      >
        <defs>
          <linearGradient id={gradId} x1="0" y1="0" x2="0" y2="1">
            <stop offset="0%" stopColor={color} stopOpacity="0.28" />
            <stop offset="100%" stopColor={color} stopOpacity="0.0" />
          </linearGradient>
        </defs>
        {filled && <path d={areaPath} fill={`url(#${gradId})`} />}
        <polyline
          fill="none"
          stroke={color}
          strokeWidth="1.75"
          strokeLinecap="round"
          strokeLinejoin="round"
          points={polyline}
        />
      </svg>
    </span>
  );
}
