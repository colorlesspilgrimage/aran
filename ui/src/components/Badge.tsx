import type { ReactNode } from 'react';
import type { StateTone } from '../format';

interface BadgeProps {
  tone?: StateTone;
  children: ReactNode;
}

export default function Badge({ tone = 'neutral', children }: BadgeProps) {
  return (
    <span className={`badge tone-${tone}`}>
      <span className="badge-dot" aria-hidden="true" />
      {children}
    </span>
  );
}
