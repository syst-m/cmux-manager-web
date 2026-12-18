/** Card + card-head — the surface unit of design.md §3. */

import type { ReactNode } from 'react';

interface Props {
  children: ReactNode;
  className?: string;
}

export function Card({ children, className }: Props) {
  return <section className={className ? `card ${className}` : 'card'}>{children}</section>;
}

interface HeadProps {
  title: string;
  /** Right-aligned link ("View all", "Open"…). */
  link?: { to: string; label: string };
  children?: ReactNode;
}

export function CardHead({ title, link, children }: HeadProps) {
  return (
    <div className="card-head">
      <h3>{title}</h3>
      {children}
      {link && (
        <a className="link" href={link.to}>
          {link.label}
        </a>
      )}
    </div>
  );
}