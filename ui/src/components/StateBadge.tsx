import { formatLabel, stateTone } from '../format';
import Badge from './Badge';

interface StateBadgeProps {
  state: string;
}

export default function StateBadge({ state }: StateBadgeProps) {
  return <Badge tone={stateTone(state)}>{formatLabel(state)}</Badge>;
}
