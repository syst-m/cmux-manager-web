/** Card + card-head — the surface unit of design.md §3. */

import type { ReactNode } from 'react';
import { Link } from 'react-router-dom';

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
      {/* M4: a bare <a href> did a full document reload instead of a client-side
          navigation, throwing away the app shell and the live socket. */}
      {link && (
        <Link className="link" to={link.to}>
          {link.label}
        </Link>
      )}
    </div>
  );
}