export function Bars({
  points,
}: {
  points: { key: string; label: string; value: number; title: string }[];
}) {
  const peak = Math.max(...points.map((item) => item.value), 1);
  if (points.length === 0) return null;
  return (
    <div className="panel-card panel-card-body">
      <div className="flex h-28 items-end gap-1.5" role="img" aria-label="Requests by day">
        {points.map((point) => (
          <div
            key={point.key}
            className="group flex h-full min-w-0 flex-1 flex-col justify-end"
            title={point.title}
          >
            <div
              className="rounded-t bg-gradient-to-t from-brand-500/70 to-brand-400 transition-[height,background-color] duration-300 group-hover:from-brand-600 group-hover:to-brand-500 motion-reduce:transition-none"
              style={{ height: `${Math.max(4, (point.value / peak) * 100)}%` }}
            />
            <span className="mt-1.5 truncate text-center text-[10px] text-gray-400 tabular-nums dark:text-gray-500">
              {point.label}
            </span>
          </div>
        ))}
      </div>
    </div>
  );
}
