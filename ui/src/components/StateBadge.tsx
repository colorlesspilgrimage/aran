import { formatLabel, stateTone } from '../format';

interface StateBadgeProps {
  state: string;
}

export default function StateBadge({ state }: StateBadgeProps) {
  return (
    <span className={`badge tone-${stateTone(state)}`}>
      <span className="badge-dot" aria-hidden="true" />
      {formatLabel(state)}
    </span>
  );
}
