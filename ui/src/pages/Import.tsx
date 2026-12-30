import { useState } from 'react';
import type { ChangeEvent, FormEvent } from 'react';
import { api, errorMessage } from '../api';
import type { ImportReport } from '../api';

interface ImportPageProps {
  orgId: string;
}

export default function ImportPage({ orgId }: ImportPageProps) {
  const [csv, setCsv] = useState('');
  const [fileName, setFileName] = useState<string | null>(null);
  const [csvError, setCsvError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [report, setReport] = useState<ImportReport | null>(null);
  const [status, setStatus] = useState<string | null>(null);

  async function handleFile(e: ChangeEvent<HTMLInputElement>) {
    const file = e.target.files?.[0];
    if (!file) return;
    setError(null);
    try {
      const text = await file.text();
      setCsv(text);
      setFileName(file.name);
      setCsvError(null);
      setReport(null);
      setStatus(null);
    } catch {
      setError('Could not read that file. Paste the CSV data instead.');
    }
  }

  async function handleSubmit(e: FormEvent) {
    e.preventDefault();
    if (!csv.trim()) {
      setCsvError('Paste CSV data or choose a file first.');
      document.getElementById('import-csv')?.focus();
      return;
    }
    setBusy(true);
    setError(null);
    setStatus(null);
    try {
      const res = await api.importInvoices(orgId, csv);
      setReport(res.report);
      setStatus(
        `Import finished: ${res.report.created} created, ${res.report.skipped} skipped.`,
      );
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  function handleClear() {
    setCsv('');
    setFileName(null);
    setCsvError(null);
    setError(null);
    setReport(null);
    setStatus(null);
    const input = document.getElementById('import-file') as HTMLInputElement | null;
    if (input) input.value = '';
  }

  return (
    <div className="page">
      <div className="page-head">
        <div>
          <h1 className="page-title">Import invoices</h1>
          <p className="page-sub">
            Upload or paste a CSV of invoices. Missing debtors are created for you.
          </p>
        </div>
      </div>

      {error && (
        <div className="alert" role="alert">
          <p>{error}</p>
        </div>
      )}
      {status && (
        <p className="form-status form-status-panel" role="status">
          {status}
        </p>
      )}

      <div className="form-layout">
        <form className="panel panel-pad" onSubmit={handleSubmit} noValidate>
          <div className="field">
            <label htmlFor="import-file">CSV file</label>
            <input
              id="import-file"
              type="file"
              accept=".csv,text/csv"
              onChange={handleFile}
              disabled={busy}
              aria-describedby="import-file-hint"
            />
            <p className="hint" id="import-file-hint">
              {fileName ? `Loaded ${fileName}. You can edit it below.` : 'Optional. Choose a .csv file to fill the box below.'}
            </p>
          </div>

          <div className="field">
            <label htmlFor="import-csv">CSV data</label>
            <textarea
              id="import-csv"
              name="csv"
              className="csv-area"
              rows={12}
              spellCheck={false}
              value={csv}
              onChange={(e) => {
                setCsv(e.target.value);
                if (csvError) setCsvError(null);
              }}
              disabled={busy}
              aria-invalid={csvError ? true : undefined}
              aria-describedby={csvError ? 'import-csv-hint import-csv-error' : 'import-csv-hint'}
            />
            {csvError && (
              <p className="field-error" id="import-csv-error" aria-live="polite">
                {csvError}
              </p>
            )}
            <p className="hint" id="import-csv-hint">
              Include the header row. One invoice per line.
            </p>
          </div>

          <div className="form-actions">
            <button type="submit" className="btn btn-primary" disabled={busy}>
              {busy ? 'Importing…' : 'Import invoices'}
            </button>
            <button
              type="button"
              className="btn btn-secondary"
              onClick={handleClear}
              disabled={busy || (!csv && !report)}
            >
              Clear
            </button>
          </div>
        </form>

        <aside className="panel form-note" aria-labelledby="columns-heading">
          <h2 id="columns-heading">Expected columns</h2>
          <p className="hint">The first row names the columns:</p>
          <ul className="column-list">
            <li>
              <span className="mono">number</span> — invoice number, required.
            </li>
            <li>
              <span className="mono">debtor_name</span> — debtor name, required.
            </li>
            <li>
              <span className="mono">debtor_kind</span> — business or consumer.
            </li>
            <li>
              <span className="mono">debtor_email</span> — debtor email address.
            </li>
            <li>
              <span className="mono">debtor_address</span> — postal address (used for
              legal documents).
            </li>
            <li>
              <span className="mono">debtor_state</span> — two-letter US state (used for
              limitation deadlines).
            </li>
            <li>
              <span className="mono">amount</span> — required. In dollars; prefix with{' '}
              <span className="mono">c:</span> for cents.
            </li>
            <li>
              <span className="mono">due_date</span> — YYYY-MM-DD, required.
            </li>
            <li>
              <span className="mono">issue_date</span> — YYYY-MM-DD.
            </li>
            <li>
              <span className="mono">description</span> — short note.
            </li>
            <li>
              <span className="mono">external_ref</span> — your own reference.
            </li>
          </ul>
        </aside>
      </div>

      {report && (
        <section
          className="panel panel-pad import-report"
          aria-labelledby="report-heading"
        >
          <h2 className="panel-title" id="report-heading">
            Import report
          </h2>
          <dl className="figure-list report-figures">
            <div>
              <dt>Rows read</dt>
              <dd className="num">{report.rows}</dd>
            </div>
            <div>
              <dt>Created</dt>
              <dd className="num">{report.created}</dd>
            </div>
            <div>
              <dt>Skipped</dt>
              <dd className="num">{report.skipped}</dd>
            </div>
          </dl>
          {report.errors && report.errors.length > 0 ? (
            <div className="table-wrap">
              <table className="table">
                <thead>
                  <tr>
                    <th>Error</th>
                  </tr>
                </thead>
                <tbody>
                  {report.errors.map((msg, i) => (
                    <tr key={i}>
                      <td className="error-cell">{msg}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          ) : (
            <p className="empty-inline">No rows failed.</p>
          )}
        </section>
      )}
    </div>
  );
}
