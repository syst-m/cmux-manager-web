/**
 * Loading skeletons — a sweep-animated block per shape the page will show.
 * Skeletons, not spinners (ux.md §5): the page's own layout stays in place
 * while the data lands, so nothing reflows underneath the reader.
 */

interface RowsProps {
  n?: number;
  className?: string;
}

export function SkelRows({ n = 6, className }: RowsProps) {
  return (
    <div className="skel-rows" aria-busy="true" aria-label="Loading">
      {Array.from({ length: n }, (_, i) => (
        <div key={i} className={`skel skel-row${className ? ` ${className}` : ''}`} />
      ))}
    </div>
  );
}

export function SkelCards({ n = 6 }: { n?: number }) {
  return (
    <div className="grid" aria-busy="true" aria-label="Loading">
      {Array.from({ length: n }, (_, i) => (
        <div key={i} className="skel skel-card" />
      ))}
    </div>
  );
}

export function SkelStats({ n = 4 }: { n?: number }) {
  return (
    <div className="statgrid" aria-busy="true" aria-label="Loading">
      {Array.from({ length: n }, (_, i) => (
        <div key={i} className="skel skel-stat" />
      ))}
    </div>
  );
}