import type { Org } from '../api';
import { roleLabel } from '../format';

interface OrgPickerProps {
  orgs: Org[];
  onSelect: (orgId: string) => void;
}

export default function OrgPicker({ orgs, onSelect }: OrgPickerProps) {
  return (
    <div className="page">
      <div className="page-head">
        <div>
          <h1 className="page-title">Choose an organization</h1>
          <p className="page-sub">Pick the organization whose cases you want to work on.</p>
        </div>
      </div>

      {orgs.length === 0 ? (
        <div className="panel empty-state">
          <h2>No organizations yet</h2>
          <p>
            Ask an owner to invite you, or create an organization with the aran CLI. Once
            you&apos;re a member, it will appear here.
          </p>
        </div>
      ) : (
        <div className="panel org-panel">
          <ul className="org-list">
            {orgs.map((org) => (
              <li key={org.id}>
                <button type="button" className="org-row" onClick={() => onSelect(org.id)}>
                  <span className="org-row-main">
                    <span className="org-name">{org.name}</span>
                    <span className="org-meta">{roleLabel(org.role)}</span>
                  </span>
                  <span className="org-open" aria-hidden="true">
                    Open
                  </span>
                </button>
              </li>
            ))}
          </ul>
        </div>
      )}
    </div>
  );
}
