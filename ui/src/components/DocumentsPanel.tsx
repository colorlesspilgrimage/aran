import { useEffect, useState } from 'react';
import type { FormEvent } from 'react';
import { api, errorMessage } from '../api';
import type { EvidenceBundle, LegalDoc, LimitationResponse } from '../api';
import {
  formatDate,
  legalDocKindLabel,
  shortHash,
} from '../format';
import Badge from './Badge';

interface DocumentsPanelProps {
  orgId: string;
  caseId: string;
  onChanged: () => void;
}

type DocKind = 'demand_letter' | 'pre_action' | 'small_claims_packet';

const DOC_KINDS: DocKind[] = ['demand_letter', 'pre_action', 'small_claims_packet'];

function downloadPath(orgId: string, caseId: string, docId: string): string {
  return `/api/orgs/${encodeURIComponent(orgId)}/cases/${encodeURIComponent(caseId)}/legal-docs/${encodeURIComponent(docId)}/download`;
}

export default function DocumentsPanel({ orgId, caseId, onChanged }: DocumentsPanelProps) {
  const [docs, setDocs] = useState<LegalDoc[]>([]);
  const [limitation, setLimitation] = useState<LimitationResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [reloadKey, setReloadKey] = useState(0);

  const [kind, setKind] = useState<DocKind>('demand_letter');
  const [generating, setGenerating] = useState(false);
  const [bundleBusy, setBundleBusy] = useState(false);
  const [docBusyId, setDocBusyId] = useState<string | null>(null);
  const [bundle, setBundle] = useState<EvidenceBundle | null>(null);
  const [openDoc, setOpenDoc] = useState<{ id: string; text: string } | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [status, setStatus] = useState<string | null>(null);

  useEffect(() => {
    let cancelled = false;
    setLoading(true);
    setLoadError(null);
    Promise.all([api.listLegalDocs(orgId, caseId), api.getLimitation(orgId, caseId)])
      .then(([docsRes, limitationRes]) => {
        if (cancelled) return;
        setDocs(docsRes.legal_docs ?? []);
        setLimitation(limitationRes);
      })
      .catch((err: unknown) => {
        if (!cancelled) setLoadError(errorMessage(err));
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [orgId, caseId, reloadKey]);

  async function handleGenerate(e: FormEvent) {
    e.preventDefault();
    setGenerating(true);
    setError(null);
    setStatus(null);
    try {
      const res = await api.generateLegalDoc(orgId, caseId, { kind });
      const doc = res.legal_doc;
      setDocs((prev) => [doc, ...prev.filter((d) => d.id !== doc.id)]);
      setStatus(`${legalDocKindLabel(doc.kind || kind)} generated.`);
      onChanged();
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setGenerating(false);
    }
  }

  async function handleOpenText(doc: LegalDoc) {
    setDocBusyId(doc.id);
    setError(null);
    setStatus(null);
    try {
      const text = await api.downloadLegalDoc(orgId, caseId, doc.id);
      setOpenDoc({ id: doc.id, text });
      setStatus(`${legalDocKindLabel(doc.kind || 'document')} text opened.`);
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setDocBusyId(null);
    }
  }

  async function handleBundle() {
    setBundleBusy(true);
    setError(null);
    setStatus(null);
    try {
      const res = await api.buildBundle(orgId, caseId);
      setBundle(res.bundle);
      onChanged();
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBundleBusy(false);
    }
  }

  return (
    <section className="panel panel-pad" aria-labelledby="documents-heading">
      <div className="panel-head">
        <h2 className="panel-title" id="documents-heading">
          Documents
        </h2>
        <button
          type="button"
          className="btn btn-secondary"
          onClick={handleBundle}
          disabled={bundleBusy}
        >
          {bundleBusy ? 'Building bundle…' : 'Build evidence bundle'}
        </button>
      </div>

      {loading && (
        <div aria-busy="true">
          <span className="sr-only" role="status">
            Loading documents…
          </span>
          <div aria-hidden="true">
            <div className="skeleton skeleton-block" />
          </div>
        </div>
      )}

      {!loading && loadError && (
        <div className="alert" role="alert">
          <p>{loadError}</p>
          <button
            type="button"
            className="btn btn-secondary"
            onClick={() => setReloadKey((key) => key + 1)}
          >
            Try again
          </button>
        </div>
      )}

      {!loading && !loadError && (
        <>
          {limitation && (
            <p className="hint limitation-line">
              {limitation.known && limitation.deadline
                ? `Limitation deadline: ${formatDate(limitation.deadline)}`
                : 'Limitation deadline: not known for this case.'}
            </p>
          )}

          {error && (
            <div className="alert" role="alert">
              <p>{error}</p>
            </div>
          )}
          {status && (
            <p className="form-status" role="status">
              {status}
            </p>
          )}
          {bundle && (
            <p className="form-status bundle-result" role="status">
              Evidence bundle built · SHA-256{' '}
              <span className="mono">{bundle.sha256}</span>
              {bundle.created_at ? ` · ${formatDate(bundle.created_at)}` : ''}
            </p>
          )}

          <form className="doc-actions" onSubmit={handleGenerate} noValidate>
            <div className="field doc-kind-field">
              <label htmlFor="doc-kind">Document kind</label>
              <select
                id="doc-kind"
                name="kind"
                value={kind}
                onChange={(e) => setKind(e.target.value as DocKind)}
                disabled={generating}
              >
                {DOC_KINDS.map((k) => (
                  <option key={k} value={k}>
                    {legalDocKindLabel(k)}
                  </option>
                ))}
              </select>
            </div>
            <button type="submit" className="btn btn-primary" disabled={generating}>
              {generating ? 'Generating…' : 'Generate document'}
            </button>
          </form>

          {docs.length === 0 ? (
            <p className="empty-inline">
              No legal documents yet. Generate a demand letter when the reminder ladder is
              exhausted.
            </p>
          ) : (
            <ul className="record-list">
              {docs.map((doc) => (
                <li key={doc.id} className="record-item">
                  <div className="record-head">
                    <span className="record-title">
                      {legalDocKindLabel(doc.kind || 'document')}
                    </span>
                    {doc.approval_id ? (
                      <Badge tone="attention">Approval {doc.approval_id}</Badge>
                    ) : (
                      <Badge tone="neutral">No approval</Badge>
                    )}
                  </div>
                  <p className="record-meta">
                    <span>
                      SHA-256{' '}
                      <span className="mono" title={doc.sha256 || undefined}>
                        {shortHash(doc.sha256)}
                      </span>
                    </span>
                    {doc.template_id && <span className="tag">{doc.template_id}</span>}
                    {doc.created_at && <span>{formatDate(doc.created_at)}</span>}
                  </p>
                  <p className="record-meta">
                    <a
                      className="doc-link"
                      href={downloadPath(orgId, caseId, doc.id)}
                      onClick={(e) => {
                        e.preventDefault();
                        void handleOpenText(doc);
                      }}
                    >
                      {docBusyId === doc.id ? 'Opening…' : 'Open text'}
                    </a>
                  </p>
                </li>
              ))}
            </ul>
          )}

          {openDoc && (
            <div className="doc-view">
              <div className="panel-head">
                <h3 className="sub-heading">Document text</h3>
                <button
                  type="button"
                  className="btn btn-quiet"
                  onClick={() => setOpenDoc(null)}
                >
                  Close text
                </button>
              </div>
              <pre className="doc-text" tabIndex={0}>
                {openDoc.text}
              </pre>
            </div>
          )}
        </>
      )}
    </section>
  );
}
