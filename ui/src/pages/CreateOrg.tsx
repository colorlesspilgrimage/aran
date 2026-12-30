import { useState } from 'react';
import type { FormEvent } from 'react';
import { api, errorMessage } from '../api';
import type { Org } from '../api';

interface CreateOrgProps {
  onCreated: (org: Org, role: string) => void;
}

export default function CreateOrg({ onCreated }: CreateOrgProps) {
  const [name, setName] = useState('');
  const [fieldError, setFieldError] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  async function handleSubmit(e: FormEvent) {
    e.preventDefault();
    const trimmed = name.trim();
    if (!trimmed) {
      setFieldError('Enter the organisation name.');
      document.getElementById('create-org-name')?.focus();
      return;
    }
    setFieldError(null);
    setError(null);
    setBusy(true);
    try {
      const res = await api.createOrg({ name: trimmed });
      onCreated(res.org, res.role);
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="page">
      <div className="page-head">
        <div>
          <h1 className="page-title">Create your organisation</h1>
          <p className="page-sub">
            Your organisation holds invoices, cases, and collection settings. You can change the
            name later.
          </p>
        </div>
      </div>

      {error && (
        <div className="alert" role="alert">
          <p>{error}</p>
        </div>
      )}

      <form className="panel panel-pad create-org" onSubmit={handleSubmit} noValidate>
        <div className="field">
          <label htmlFor="create-org-name">Organisation name</label>
          <input
            id="create-org-name"
            type="text"
            name="name"
            autoComplete="organization"
            placeholder="Acme Supplies"
            value={name}
            onChange={(e) => {
              setName(e.target.value);
              if (fieldError) setFieldError(null);
            }}
            disabled={busy}
            aria-invalid={fieldError ? true : undefined}
            aria-describedby={fieldError ? 'create-org-name-error' : 'create-org-name-hint'}
            required
          />
          {fieldError && (
            <p className="field-error" id="create-org-name-error" aria-live="polite">
              {fieldError}
            </p>
          )}
          <p className="hint" id="create-org-name-hint">
            Usually your company or trading name.
          </p>
        </div>
        <div className="form-actions">
          <button type="submit" className="btn btn-primary" disabled={busy}>
            {busy ? 'Creating…' : 'Create organisation'}
          </button>
        </div>
      </form>
    </div>
  );
}
