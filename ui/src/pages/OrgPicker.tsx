import type { Org } from '../api';
import { formatLabel } from '../format';

interface OrgPickerProps {
  orgs: Org[];
  onSelect: (orgId: string) => void;
}

export default function OrgPicker({ orgs, onSelect }: OrgPickerProps) {
  return (
    <main className="page">
      <h1>Choose an organization</h1>
      {orgs.length === 0 ? (
        <div className="card empty">
          <p>You don't belong to any organization yet.</p>
          <p className="muted">Ask an owner to invite you, or create one from the CLI.</p>
        </div>
      ) : (
        <ul className="org-list">
          {orgs.map((org) => (
            <li key={org.id}>
              <button type="button" className="org-item" onClick={() => onSelect(org.id)}>
                <span className="org-name">{org.name}</span>
                <span className="badge">{formatLabel(org.role)}</span>
              </button>
            </li>
          ))}
        </ul>
      )}
    </main>
  );
}
