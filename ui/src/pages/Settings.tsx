import { useEffect, useState } from 'react';
import type { FormEvent, KeyboardEvent } from 'react';
import { api, errorMessage } from '../api';
import type { Playbook, Settings } from '../api';
import { autonomyLabel, toneLabel } from '../format';
import Badge from '../components/Badge';
import ProvidersSection from '../components/ProvidersSection';
import MailboxSection from '../components/MailboxSection';
import DiscoverySection from '../components/DiscoverySection';
import DncSection from '../components/DncSection';
import UnmatchedSection from '../components/UnmatchedSection';

interface SettingsPageProps {
  orgId: string;
}

type TabId = 'org' | 'playbook' | 'automation' | 'providers' | 'mailbox' | 'discovery' | 'dnc' | 'unmatched';

const TABS: { id: TabId; label: string }[] = [
  { id: 'org', label: 'Organization' },
  { id: 'playbook', label: 'Playbook' },
  { id: 'automation', label: 'Automation' },
  { id: 'providers', label: 'AI providers' },
  { id: 'mailbox', label: 'Mailbox' },
  { id: 'discovery', label: 'Discovery' },
  { id: 'dnc', label: 'Do not contact' },
  { id: 'unmatched', label: 'Unmatched mail' },
];

const TONES = ['firm', 'neutral', 'friendly'];
const AUTONOMIES = ['draft_only', 'approve_sensitive', 'autonomous_within_mandate'];
const CHANNELS = ['email', 'sms', 'dm'];

let rungKeySeed = 0;

function nextRungKey(): number {
  rungKeySeed += 1;
  return rungKeySeed;
}

interface RungRow {
  key: number;
  after_days: string;
  template: string;
  channel: string;
}

interface PlaybookFormState {
  name: string;
  jurisdiction: string;
  tone: string;
  autonomy: string;
  dailyCap: string;
  ladder: RungRow[];
  escalateOver: string;
  escalateAfterDays: string;
  writeOffAfterDays: string;
  quietDays: string;
  discoveryEnabled: boolean;
  offerSettlement: boolean;
  inviteSettlement: boolean;
}

function toFormState(pb: Playbook): PlaybookFormState {
  return {
    name: pb.name,
    jurisdiction: pb.jurisdiction,
    tone: TONES.includes(pb.tone) ? pb.tone : 'firm',
    autonomy: AUTONOMIES.includes(pb.default_autonomy) ? pb.default_autonomy : 'approve_sensitive',
    dailyCap: String(pb.daily_send_cap),
    ladder: pb.ladder.map((r) => ({
      key: nextRungKey(),
      after_days: String(r.after_days),
      template: r.template,
      channel: CHANNELS.includes(r.channel) ? r.channel : 'email',
    })),
    escalateOver: String(pb.thresholds.escalate_over_cents / 100),
    escalateAfterDays: String(pb.thresholds.escalate_after_days),
    writeOffAfterDays: String(pb.thresholds.write_off_after_days),
    quietDays: String(pb.thresholds.quiet_days_after_ptp),
    discoveryEnabled: pb.discovery_enabled,
    offerSettlement: pb.offer_settlement,
    inviteSettlement: pb.invite_settlement,
  };
}

function validatePlaybook(form: PlaybookFormState): Record<string, string> {
  const errs: Record<string, string> = {};
  if (!/^\d+$/.test(form.dailyCap.trim()) || Number(form.dailyCap) < 1) {
    errs['pb-daily-cap'] = 'Enter a daily send cap of 1 or more.';
  }
  form.ladder.forEach((row, i) => {
    if (!/^\d+$/.test(row.after_days.trim())) {
      errs[`ladder-${i}-after_days`] = 'Enter 0 or more days.';
    }
    if (!row.template.trim()) {
      errs[`ladder-${i}-template`] = 'Enter a template id.';
    }
    if (!row.channel) {
      errs[`ladder-${i}-channel`] = 'Choose a channel.';
    }
  });
  const dollars = Number(form.escalateOver);
  if (!form.escalateOver.trim() || !Number.isFinite(dollars) || dollars < 0) {
    errs['pb-escalate-over'] = 'Enter an amount of 0 or more.';
  }
  if (!/^\d+$/.test(form.escalateAfterDays.trim())) {
    errs['pb-escalate-after-days'] = 'Enter 0 or more days.';
  }
  if (!/^\d+$/.test(form.writeOffAfterDays.trim())) {
    errs['pb-write-off-after-days'] = 'Enter 0 or more days.';
  }
  if (!/^\d+$/.test(form.quietDays.trim())) {
    errs['pb-quiet-days'] = 'Enter 0 or more days.';
  }
  return errs;
}

function fromFormState(form: PlaybookFormState, base: Playbook): Playbook {
  return {
    ...base,
    name: form.name,
    jurisdiction: form.jurisdiction,
    tone: form.tone,
    ladder: form.ladder.map((r, i) => ({
      level: i + 1,
      after_days: Number(r.after_days),
      template: r.template.trim(),
      channel: r.channel,
    })),
    thresholds: {
      ...base.thresholds,
      escalate_over_cents: Math.round(Number(form.escalateOver) * 100),
      escalate_after_days: Number(form.escalateAfterDays),
      write_off_after_days: Number(form.writeOffAfterDays),
      quiet_days_after_ptp: Number(form.quietDays),
    },
    default_autonomy: form.autonomy,
    daily_send_cap: Number(form.dailyCap),
    discovery_enabled: form.discoveryEnabled,
    offer_settlement: form.offerSettlement,
    invite_settlement: form.inviteSettlement,
  };
}

export default function SettingsPage({ orgId }: SettingsPageProps) {
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [reloadKey, setReloadKey] = useState(0);
  const [tab, setTab] = useState<TabId>('org');

  const [settings, setSettings] = useState<Settings>({});
  const [orgName, setOrgName] = useState('');
  const [orgAddress, setOrgAddress] = useState('');
  const [replyDomain, setReplyDomain] = useState('');
  const [orgErrors, setOrgErrors] = useState<Record<string, string>>({});
  const [orgBusy, setOrgBusy] = useState(false);
  const [orgError, setOrgError] = useState<string | null>(null);
  const [orgStatus, setOrgStatus] = useState<string | null>(null);

  const [sendingPaused, setSendingPaused] = useState(false);
  const [sendingBusy, setSendingBusy] = useState(false);
  const [sendingError, setSendingError] = useState<string | null>(null);
  const [sendingStatus, setSendingStatus] = useState<string | null>(null);

  const [playbook, setPlaybook] = useState<Playbook | null>(null);
  const [form, setForm] = useState<PlaybookFormState | null>(null);
  const [packReviewed, setPackReviewed] = useState(true);
  const [pbErrors, setPbErrors] = useState<Record<string, string>>({});
  const [pbBusy, setPbBusy] = useState(false);
  const [pbError, setPbError] = useState<string | null>(null);
  const [pbStatus, setPbStatus] = useState<string | null>(null);

  const [stripeKey, setStripeKey] = useState('');
  const [stripeWebhook, setStripeWebhook] = useState('');
  const [stripeBusy, setStripeBusy] = useState(false);
  const [stripeError, setStripeError] = useState<string | null>(null);
  const [stripeStatus, setStripeStatus] = useState<string | null>(null);

  const stripeKeyConfigured = Boolean((settings.stripe_secret_key ?? '').trim());
  const stripeWebhookConfigured = Boolean((settings.stripe_webhook_secret ?? '').trim());

  function applyOrgSettings(next: Settings) {
    setSettings(next);
    setOrgName(next.org_name ?? '');
    setOrgAddress(next.org_address ?? '');
    setReplyDomain(next.reply_domain ?? '');
    setSendingPaused(next.sending_paused === 'true');
  }

  async function handleToggleSending(paused: boolean) {
    setSendingBusy(true);
    setSendingError(null);
    setSendingStatus(null);
    try {
      const payload: Settings = { ...settings, sending_paused: paused ? 'true' : 'false' };
      const res = await api.saveSettings(orgId, payload);
      applyOrgSettings({ ...payload, ...(res.settings ?? {}) });
      setSendingStatus(
        paused
          ? 'Sending paused. Nothing will leave the outbox until you resume.'
          : 'Sending resumed.',
      );
    } catch (err) {
      setSendingError(errorMessage(err));
    } finally {
      setSendingBusy(false);
    }
  }

  useEffect(() => {
    let cancelled = false;
    setLoading(true);
    setError(null);
    Promise.all([api.getSettings(orgId), api.getPlaybook(orgId)])
      .then(([settingsRes, pbRes]) => {
        if (cancelled) return;
        applyOrgSettings(settingsRes.settings ?? {});
        setPlaybook(pbRes.playbook);
        setForm(toFormState(pbRes.playbook));
        setPackReviewed(pbRes.pack_reviewed === true);
      })
      .catch((err: unknown) => {
        if (!cancelled) setError(errorMessage(err));
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [orgId, reloadKey]);

  function updateForm(patch: Partial<PlaybookFormState>) {
    setForm((prev) => (prev ? { ...prev, ...patch } : prev));
  }

  function updateRung(index: number, patch: Partial<RungRow>) {
    setForm((prev) =>
      prev
        ? { ...prev, ladder: prev.ladder.map((r, i) => (i === index ? { ...r, ...patch } : r)) }
        : prev,
    );
  }

  function clearPbError(key: string) {
    setPbErrors((prev) => (prev[key] ? { ...prev, [key]: '' } : prev));
  }

  function addRung() {
    setForm((prev) => {
      if (!prev) return prev;
      const last = prev.ladder[prev.ladder.length - 1];
      const parsed = last ? Number(last.after_days) : 0;
      const nextAfter = Number.isFinite(parsed) ? parsed + 7 : 7;
      return {
        ...prev,
        ladder: [
          ...prev.ladder,
          {
            key: nextRungKey(),
            after_days: String(nextAfter),
            template: `reminder_${prev.ladder.length + 1}`,
            channel: last?.channel || 'email',
          },
        ],
      };
    });
    setPbErrors({});
  }

  function removeRung(index: number) {
    setForm((prev) =>
      prev && prev.ladder.length > 1
        ? { ...prev, ladder: prev.ladder.filter((_, i) => i !== index) }
        : prev,
    );
    setPbErrors({});
  }

  async function handleSaveOrg(e: FormEvent) {
    e.preventDefault();
    const errs: Record<string, string> = {};
    if (!orgName.trim()) {
      errs['org-name'] = 'Enter the organization name.';
    }
    if (!replyDomain.trim()) {
      errs['org-reply-domain'] = 'Enter the reply domain.';
    } else if (/\s/.test(replyDomain.trim())) {
      errs['org-reply-domain'] = 'Enter the domain without spaces.';
    }
    setOrgErrors(errs);
    const first = Object.keys(errs)[0];
    if (first) {
      document.getElementById(first)?.focus();
      return;
    }
    setOrgBusy(true);
    setOrgError(null);
    setOrgStatus(null);
    try {
      const payload: Settings = {
        ...settings,
        org_name: orgName.trim(),
        org_address: orgAddress.trim(),
        reply_domain: replyDomain.trim(),
      };
      const res = await api.saveSettings(orgId, payload);
      applyOrgSettings({ ...payload, ...(res.settings ?? {}) });
      setOrgStatus('Organization settings saved.');
    } catch (err) {
      setOrgError(errorMessage(err));
    } finally {
      setOrgBusy(false);
    }
  }

  async function handleSavePlaybook(e: FormEvent) {
    e.preventDefault();
    if (!form || !playbook) return;
    const errs = validatePlaybook(form);
    setPbErrors(errs);
    const first = Object.keys(errs)[0];
    if (first) {
      document.getElementById(first)?.focus();
      return;
    }
    setPbBusy(true);
    setPbError(null);
    setPbStatus(null);
    try {
      const res = await api.savePlaybook(orgId, fromFormState(form, playbook));
      setPlaybook(res.playbook);
      setForm(toFormState(res.playbook));
      if (res.pack_reviewed !== undefined) setPackReviewed(res.pack_reviewed === true);
      setPbStatus('Playbook saved.');
    } catch (err) {
      setPbError(errorMessage(err));
    } finally {
      setPbBusy(false);
    }
  }

  async function handleSaveStripe(e: FormEvent) {
    e.preventDefault();
    const key = stripeKey.trim();
    const webhook = stripeWebhook.trim();
    if (!key && !webhook) {
      setStripeError('Enter a Stripe secret key or webhook secret to save.');
      return;
    }
    setStripeBusy(true);
    setStripeError(null);
    setStripeStatus(null);
    try {
      const payload: Settings = { ...settings };
      if (key) payload.stripe_secret_key = key;
      if (webhook) payload.stripe_webhook_secret = webhook;
      const res = await api.saveSettings(orgId, payload);
      setSettings({ ...payload, ...(res.settings ?? {}) });
      setStripeKey('');
      setStripeWebhook('');
      setStripeStatus('Stripe settings saved.');
    } catch (err) {
      setStripeError(errorMessage(err));
    } finally {
      setStripeBusy(false);
    }
  }

  function selectTab(id: TabId) {
    setTab(id);
  }

  function handleTabKey(e: KeyboardEvent<HTMLButtonElement>, id: TabId) {
    const index = TABS.findIndex((t) => t.id === id);
    let next: number | null = null;
    if (e.key === 'ArrowRight') next = (index + 1) % TABS.length;
    else if (e.key === 'ArrowLeft') next = (index - 1 + TABS.length) % TABS.length;
    else if (e.key === 'Home') next = 0;
    else if (e.key === 'End') next = TABS.length - 1;
    if (next === null) return;
    e.preventDefault();
    const target = TABS[next];
    if (!target) return;
    setTab(target.id);
    document.getElementById(`tab-${target.id}`)?.focus();
  }

  function orgDescribedBy(key: string, hint?: string): string | undefined {
    const parts = [hint, orgErrors[key] ? `${key}-error` : null].filter(Boolean);
    return parts.length > 0 ? parts.join(' ') : undefined;
  }

  function pbDescribedBy(key: string, hint?: string): string | undefined {
    const parts = [hint, pbErrors[key] ? `${key}-error` : null].filter(Boolean);
    return parts.length > 0 ? parts.join(' ') : undefined;
  }

  return (
    <div className="page">
      <div className="page-head">
        <div>
          <h1 className="page-title">Settings</h1>
          <p className="page-sub">Organization details, collection playbook, and automation.</p>
        </div>
      </div>

      {loading && (
        <div aria-busy="true">
          <span className="sr-only" role="status">
            Loading settings…
          </span>
          <div className="panel panel-pad" aria-hidden="true">
            <div className="skeleton skeleton-title" />
            <div className="skeleton skeleton-block" />
            <div className="skeleton skeleton-block" />
          </div>
        </div>
      )}

      {!loading && error && (
        <div className="alert" role="alert">
          <p>{error}</p>
          <button
            type="button"
            className="btn btn-secondary"
            onClick={() => setReloadKey((key) => key + 1)}
          >
            Try again
          </button>
        </div>
      )}

      {!loading && !error && form && playbook && (
        <div className="settings-layout">
          <div className="tabs" role="tablist" aria-label="Settings sections">
            {TABS.map((t) => (
              <button
                key={t.id}
                id={`tab-${t.id}`}
                type="button"
                role="tab"
                className="tab"
                aria-selected={tab === t.id}
                aria-controls={`panel-${t.id}`}
                tabIndex={tab === t.id ? 0 : -1}
                onClick={() => selectTab(t.id)}
                onKeyDown={(e) => handleTabKey(e, t.id)}
              >
                {t.label}
              </button>
            ))}
          </div>

          {tab === 'org' && (
            <div role="tabpanel" id="panel-org" aria-labelledby="tab-org">
              {orgError && (
                <div className="alert" role="alert">
                  <p>{orgError}</p>
                </div>
              )}
              {orgStatus && (
                <p className="form-status form-status-panel" role="status">
                  {orgStatus}
                </p>
              )}
              <form
                className="panel panel-pad settings-form"
                onSubmit={handleSaveOrg}
                noValidate
              >
                <h2 className="panel-title">Organization details</h2>
                <p className="hint panel-hint">
                  Used in messages and as the reply address for debtor responses.
                </p>
                <div className="field">
                  <label htmlFor="org-name">Organization name</label>
                  <input
                    id="org-name"
                    type="text"
                    name="org_name"
                    value={orgName}
                    onChange={(e) => {
                      setOrgName(e.target.value);
                      if (orgErrors['org-name']) setOrgErrors((p) => ({ ...p, 'org-name': '' }));
                    }}
                    disabled={orgBusy}
                    aria-invalid={orgErrors['org-name'] ? true : undefined}
                    aria-describedby={orgDescribedBy('org-name')}
                    required
                  />
                  {orgErrors['org-name'] && (
                    <p className="field-error" id="org-name-error" aria-live="polite">
                      {orgErrors['org-name']}
                    </p>
                  )}
                </div>
                <div className="field">
                  <label htmlFor="org-address">Address</label>
                  <textarea
                    id="org-address"
                    name="org_address"
                    rows={3}
                    value={orgAddress}
                    onChange={(e) => setOrgAddress(e.target.value)}
                    disabled={orgBusy}
                    aria-describedby="org-address-hint"
                  />
                  <p className="hint" id="org-address-hint">
                    Optional. Shown in the signature of messages.
                  </p>
                </div>
                <div className="field">
                  <label htmlFor="org-reply-domain">Reply domain</label>
                  <input
                    id="org-reply-domain"
                    type="text"
                    name="reply_domain"
                    value={replyDomain}
                    onChange={(e) => {
                      setReplyDomain(e.target.value);
                      if (orgErrors['org-reply-domain']) {
                        setOrgErrors((p) => ({ ...p, 'org-reply-domain': '' }));
                      }
                    }}
                    disabled={orgBusy}
                    aria-invalid={orgErrors['org-reply-domain'] ? true : undefined}
                    aria-describedby={orgDescribedBy('org-reply-domain', 'org-reply-domain-hint')}
                    required
                  />
                  {orgErrors['org-reply-domain'] && (
                    <p className="field-error" id="org-reply-domain-error" aria-live="polite">
                      {orgErrors['org-reply-domain']}
                    </p>
                  )}
                  <p className="hint" id="org-reply-domain-hint">
                    The domain used for case reply addresses, for example mail.example.com.
                  </p>
                </div>
                <div className="form-actions">
                  <button type="submit" className="btn btn-primary" disabled={orgBusy}>
                    {orgBusy ? 'Saving…' : 'Save organization'}
                  </button>
                </div>
              </form>
            </div>
          )}

          {tab === 'playbook' && (
            <div role="tabpanel" id="panel-playbook" aria-labelledby="tab-playbook">
              {!packReviewed && (
                <div className="notice">
                  <Badge tone="attention">Pack not reviewed</Badge>
                  <p>
                    The legal pack for {form.jurisdiction || 'this jurisdiction'} has not been
                    reviewed. Review the templates and disclosures before sending reminders.
                  </p>
                </div>
              )}
              {pbError && (
                <div className="alert" role="alert">
                  <p>{pbError}</p>
                </div>
              )}
              {pbStatus && (
                <p className="form-status form-status-panel" role="status">
                  {pbStatus}
                </p>
              )}
              <form
                className="panel panel-pad settings-form"
                onSubmit={handleSavePlaybook}
                noValidate
              >
                <h2 className="panel-title">Collection playbook</h2>
                <p className="hint panel-hint">
                  {form.name || 'Playbook'} · Jurisdiction {form.jurisdiction || '—'}
                </p>

                <div className="field-row">
                  <div className="field">
                    <label htmlFor="pb-tone">Tone</label>
                    <select
                      id="pb-tone"
                      name="tone"
                      value={form.tone}
                      onChange={(e) => updateForm({ tone: e.target.value })}
                      disabled={pbBusy}
                      aria-describedby="pb-tone-hint"
                    >
                      {TONES.map((t) => (
                        <option key={t} value={t}>
                          {toneLabel(t)}
                        </option>
                      ))}
                    </select>
                    <p className="hint" id="pb-tone-hint">
                      How reminders read to the debtor.
                    </p>
                  </div>
                  <div className="field">
                    <label htmlFor="pb-autonomy">Default autonomy</label>
                    <select
                      id="pb-autonomy"
                      name="default_autonomy"
                      value={form.autonomy}
                      onChange={(e) => updateForm({ autonomy: e.target.value })}
                      disabled={pbBusy}
                      aria-describedby="pb-autonomy-hint"
                    >
                      {AUTONOMIES.map((a) => (
                        <option key={a} value={a}>
                          {autonomyLabel(a)}
                        </option>
                      ))}
                    </select>
                    <p className="hint" id="pb-autonomy-hint">
                      What the agent may do on its own for new cases.
                    </p>
                  </div>
                </div>

                <div className="field-row">
                  <div className="field">
                    <label htmlFor="pb-daily-cap">Daily send cap</label>
                    <input
                      id="pb-daily-cap"
                      type="number"
                      name="daily_send_cap"
                      min="1"
                      step="1"
                      value={form.dailyCap}
                      onChange={(e) => {
                        updateForm({ dailyCap: e.target.value });
                        clearPbError('pb-daily-cap');
                      }}
                      disabled={pbBusy}
                      aria-invalid={pbErrors['pb-daily-cap'] ? true : undefined}
                      aria-describedby={pbDescribedBy('pb-daily-cap', 'pb-daily-cap-hint')}
                      required
                    />
                    {pbErrors['pb-daily-cap'] && (
                      <p className="field-error" id="pb-daily-cap-error" aria-live="polite">
                        {pbErrors['pb-daily-cap']}
                      </p>
                    )}
                    <p className="hint" id="pb-daily-cap-hint">
                      Most messages sent to debtors in one day.
                    </p>
                  </div>
                  <div className="field">
                    <label htmlFor="pb-jurisdiction">Jurisdiction</label>
                    <input
                      id="pb-jurisdiction"
                      type="text"
                      value={form.jurisdiction || 'Not set'}
                      readOnly
                      aria-describedby="pb-jurisdiction-hint"
                    />
                    <p className="hint" id="pb-jurisdiction-hint">
                      Set by the legal pack for this organization.
                    </p>
                  </div>
                </div>

                <fieldset className="field-group">
                  <legend>Reminder ladder</legend>
                  <p className="hint group-hint">
                    Send the next reminder once a case has been past due for the days shown. Rungs
                    run in order.
                  </p>
                  <div className="ladder">
                    <div className="ladder-head" aria-hidden="true">
                      <span>Step</span>
                      <span>Days after due</span>
                      <span>Template</span>
                      <span>Channel</span>
                      <span />
                    </div>
                    {form.ladder.map((row, i) => {
                      const afterKey = `ladder-${i}-after_days`;
                      const tplKey = `ladder-${i}-template`;
                      const chKey = `ladder-${i}-channel`;
                      return (
                        <div className="ladder-row" key={row.key}>
                          <span className="ladder-level num">Level {i + 1}</span>
                          <div className="ladder-cell">
                            <span className="ladder-label" aria-hidden="true">
                              Days after due
                            </span>
                            <input
                              id={afterKey}
                              type="number"
                              min="0"
                              step="1"
                              value={row.after_days}
                              aria-label={`Level ${i + 1} days after due`}
                              aria-invalid={pbErrors[afterKey] ? true : undefined}
                              aria-describedby={pbDescribedBy(afterKey)}
                              onChange={(e) => {
                                updateRung(i, { after_days: e.target.value });
                                clearPbError(afterKey);
                              }}
                              disabled={pbBusy}
                            />
                            {pbErrors[afterKey] && (
                              <p
                                className="field-error"
                                id={`${afterKey}-error`}
                                aria-live="polite"
                              >
                                {pbErrors[afterKey]}
                              </p>
                            )}
                          </div>
                          <div className="ladder-cell">
                            <span className="ladder-label" aria-hidden="true">
                              Template
                            </span>
                            <input
                              id={tplKey}
                              type="text"
                              value={row.template}
                              aria-label={`Level ${i + 1} template`}
                              aria-invalid={pbErrors[tplKey] ? true : undefined}
                              aria-describedby={pbDescribedBy(tplKey)}
                              onChange={(e) => {
                                updateRung(i, { template: e.target.value });
                                clearPbError(tplKey);
                              }}
                              disabled={pbBusy}
                            />
                            {pbErrors[tplKey] && (
                              <p className="field-error" id={`${tplKey}-error`} aria-live="polite">
                                {pbErrors[tplKey]}
                              </p>
                            )}
                          </div>
                          <div className="ladder-cell">
                            <span className="ladder-label" aria-hidden="true">
                              Channel
                            </span>
                            <select
                              id={chKey}
                              value={row.channel}
                              aria-label={`Level ${i + 1} channel`}
                              aria-invalid={pbErrors[chKey] ? true : undefined}
                              aria-describedby={pbDescribedBy(chKey)}
                              onChange={(e) => {
                                updateRung(i, { channel: e.target.value });
                                clearPbError(chKey);
                              }}
                              disabled={pbBusy}
                            >
                              <option value="email">Email</option>
                              <option value="sms">SMS</option>
                              <option value="dm">Direct message</option>
                            </select>
                            {pbErrors[chKey] && (
                              <p className="field-error" id={`${chKey}-error`} aria-live="polite">
                                {pbErrors[chKey]}
                              </p>
                            )}
                          </div>
                          <button
                            type="button"
                            className="btn btn-quiet"
                            onClick={() => removeRung(i)}
                            disabled={pbBusy || form.ladder.length <= 1}
                            aria-label={`Remove level ${i + 1}`}
                          >
                            Remove
                          </button>
                        </div>
                      );
                    })}
                  </div>
                  <div className="inline-actions">
                    <button
                      type="button"
                      className="btn btn-secondary"
                      onClick={addRung}
                      disabled={pbBusy}
                    >
                      Add rung
                    </button>
                    {form.ladder.length <= 1 && (
                      <span className="hint">At least one rung is required.</span>
                    )}
                  </div>
                </fieldset>

                <fieldset className="field-group">
                  <legend>Thresholds</legend>
                  <div className="field-row">
                    <div className="field">
                      <label htmlFor="pb-escalate-over">Escalate over</label>
                      <input
                        id="pb-escalate-over"
                        type="number"
                        min="0"
                        step="0.01"
                        inputMode="decimal"
                        value={form.escalateOver}
                        onChange={(e) => {
                          updateForm({ escalateOver: e.target.value });
                          clearPbError('pb-escalate-over');
                        }}
                        disabled={pbBusy}
                        aria-invalid={pbErrors['pb-escalate-over'] ? true : undefined}
                        aria-describedby={pbDescribedBy('pb-escalate-over', 'pb-escalate-over-hint')}
                      />
                      {pbErrors['pb-escalate-over'] && (
                        <p className="field-error" id="pb-escalate-over-error" aria-live="polite">
                          {pbErrors['pb-escalate-over']}
                        </p>
                      )}
                      <p className="hint" id="pb-escalate-over-hint">
                        In dollars. Escalate when the outstanding amount is at least this. Use 0 to
                        ignore the amount.
                      </p>
                    </div>
                    <div className="field">
                      <label htmlFor="pb-escalate-after-days">Escalate after days</label>
                      <input
                        id="pb-escalate-after-days"
                        type="number"
                        min="0"
                        step="1"
                        value={form.escalateAfterDays}
                        onChange={(e) => {
                          updateForm({ escalateAfterDays: e.target.value });
                          clearPbError('pb-escalate-after-days');
                        }}
                        disabled={pbBusy}
                        aria-invalid={pbErrors['pb-escalate-after-days'] ? true : undefined}
                        aria-describedby={pbDescribedBy(
                          'pb-escalate-after-days',
                          'pb-escalate-after-days-hint',
                        )}
                      />
                      {pbErrors['pb-escalate-after-days'] && (
                        <p
                          className="field-error"
                          id="pb-escalate-after-days-error"
                          aria-live="polite"
                        >
                          {pbErrors['pb-escalate-after-days']}
                        </p>
                      )}
                      <p className="hint" id="pb-escalate-after-days-hint">
                        Days past due before a case escalates.
                      </p>
                    </div>
                  </div>
                  <div className="field-row">
                    <div className="field">
                      <label htmlFor="pb-write-off-after-days">Write off after days</label>
                      <input
                        id="pb-write-off-after-days"
                        type="number"
                        min="0"
                        step="1"
                        value={form.writeOffAfterDays}
                        onChange={(e) => {
                          updateForm({ writeOffAfterDays: e.target.value });
                          clearPbError('pb-write-off-after-days');
                        }}
                        disabled={pbBusy}
                        aria-invalid={pbErrors['pb-write-off-after-days'] ? true : undefined}
                        aria-describedby={pbDescribedBy(
                          'pb-write-off-after-days',
                          'pb-write-off-after-days-hint',
                        )}
                      />
                      {pbErrors['pb-write-off-after-days'] && (
                        <p
                          className="field-error"
                          id="pb-write-off-after-days-error"
                          aria-live="polite"
                        >
                          {pbErrors['pb-write-off-after-days']}
                        </p>
                      )}
                      <p className="hint" id="pb-write-off-after-days-hint">
                        Days with no contact before a write-off is suggested.
                      </p>
                    </div>
                    <div className="field">
                      <label htmlFor="pb-quiet-days">Quiet days after broken promise</label>
                      <input
                        id="pb-quiet-days"
                        type="number"
                        min="0"
                        step="1"
                        value={form.quietDays}
                        onChange={(e) => {
                          updateForm({ quietDays: e.target.value });
                          clearPbError('pb-quiet-days');
                        }}
                        disabled={pbBusy}
                        aria-invalid={pbErrors['pb-quiet-days'] ? true : undefined}
                        aria-describedby={pbDescribedBy('pb-quiet-days', 'pb-quiet-days-hint')}
                      />
                      {pbErrors['pb-quiet-days'] && (
                        <p className="field-error" id="pb-quiet-days-error" aria-live="polite">
                          {pbErrors['pb-quiet-days']}
                        </p>
                      )}
                      <p className="hint" id="pb-quiet-days-hint">
                        Days to wait after a broken promise before resuming outreach.
                      </p>
                    </div>
                  </div>
                </fieldset>

                <div className="form-actions">
                  <button type="submit" className="btn btn-primary" disabled={pbBusy}>
                    {pbBusy ? 'Saving…' : 'Save playbook'}
                  </button>
                </div>
              </form>
            </div>
          )}

          {tab === 'automation' && (
            <div role="tabpanel" id="panel-automation" aria-labelledby="tab-automation">
              {pbError && (
                <div className="alert" role="alert">
                  <p>{pbError}</p>
                </div>
              )}
              {pbStatus && (
                <p className="form-status form-status-panel" role="status">
                  {pbStatus}
                </p>
              )}
              <form
                className="panel panel-pad settings-form"
                onSubmit={handleSavePlaybook}
                noValidate
              >
                <h2 className="panel-title">Automation</h2>
                <p className="hint panel-hint">
                  What the collection agent may do without asking for a decision.
                </p>

                <fieldset className="field-group">
                  <legend>Contact discovery</legend>
                  <div className="field-check">
                    <input
                      id="pb-discovery-enabled"
                      type="checkbox"
                      checked={form.discoveryEnabled}
                      onChange={(e) => updateForm({ discoveryEnabled: e.target.checked })}
                      disabled={pbBusy}
                      aria-describedby="pb-discovery-enabled-hint"
                    />
                    <div>
                      <label htmlFor="pb-discovery-enabled">Search for debtor contacts</label>
                      <p className="hint" id="pb-discovery-enabled-hint">
                        Look for an email address or phone number when a case has no working
                        contact. Lookups are counted on the dashboard.
                      </p>
                    </div>
                  </div>
                </fieldset>

                <fieldset className="field-group">
                  <legend>Settlement</legend>
                  <div className="field-check">
                    <input
                      id="pb-offer-settlement"
                      type="checkbox"
                      checked={form.offerSettlement}
                      onChange={(e) => updateForm({ offerSettlement: e.target.checked })}
                      disabled={pbBusy}
                      aria-describedby="pb-offer-settlement-hint"
                    />
                    <div>
                      <label htmlFor="pb-offer-settlement">Offer a settlement</label>
                      <p className="hint" id="pb-offer-settlement-hint">
                        Let the agent propose a reduced amount or an instalment plan.
                      </p>
                    </div>
                  </div>
                  <div className="field-check">
                    <input
                      id="pb-invite-settlement"
                      type="checkbox"
                      checked={form.inviteSettlement}
                      onChange={(e) => updateForm({ inviteSettlement: e.target.checked })}
                      disabled={pbBusy}
                      aria-describedby="pb-invite-settlement-hint"
                    />
                    <div>
                      <label htmlFor="pb-invite-settlement">Accept settlement proposals</label>
                      <p className="hint" id="pb-invite-settlement-hint">
                        Record a settlement when a debtor proposes one and ask for a decision.
                      </p>
                    </div>
                  </div>
                </fieldset>

                <div className="form-actions">
                  <button type="submit" className="btn btn-primary" disabled={pbBusy}>
                    {pbBusy ? 'Saving…' : 'Save automation'}
                  </button>
                </div>
              </form>

              <section
                className="panel panel-pad settings-section settings-panel-gap"
                aria-labelledby="sending-heading"
              >
                <h2 className="panel-title" id="sending-heading">
                  Sending
                </h2>
                <p className="hint panel-hint">
                  Emergency stop. While paused, no message leaves the outbox and nothing is
                  emailed to debtors; queued messages wait until you resume.
                </p>
                {sendingError && (
                  <div className="alert" role="alert">
                    <p>{sendingError}</p>
                  </div>
                )}
                {sendingStatus && (
                  <p className="form-status" role="status">
                    {sendingStatus}
                  </p>
                )}
                <div className="field-check">
                  <input
                    id="sending-paused"
                    type="checkbox"
                    checked={sendingPaused}
                    onChange={(e) => handleToggleSending(e.target.checked)}
                    disabled={sendingBusy}
                    aria-describedby="sending-paused-hint"
                  />
                  <div>
                    <label htmlFor="sending-paused">Pause all sending</label>
                    <p className="hint" id="sending-paused-hint">
                      Use this if a campaign is going wrong or a compliance question is open.
                    </p>
                  </div>
                </div>
              </section>

              <form
                className="panel panel-pad settings-form settings-panel-gap"
                onSubmit={handleSaveStripe}
                noValidate
              >
                <h2 className="panel-title" id="stripe-heading">
                  Payments (Stripe)
                </h2>
                <p className="hint panel-hint">
                  Used to create payment links for debtors. Saved values are stored encrypted and
                  never shown again.
                </p>
                {stripeError && (
                  <div className="alert" role="alert">
                    <p>{stripeError}</p>
                  </div>
                )}
                {stripeStatus && (
                  <p className="form-status" role="status">
                    {stripeStatus}
                  </p>
                )}
                <div className="field">
                  <div className="field-head">
                    <label htmlFor="stripe-secret-key">Stripe secret key</label>
                    <Badge tone={stripeKeyConfigured ? 'good' : 'neutral'}>
                      {stripeKeyConfigured ? 'Configured' : 'Not configured'}
                    </Badge>
                  </div>
                  <input
                    id="stripe-secret-key"
                    type="password"
                    name="stripe_secret_key"
                    autoComplete="off"
                    value={stripeKey}
                    onChange={(e) => setStripeKey(e.target.value)}
                    disabled={stripeBusy}
                    aria-describedby="stripe-secret-key-hint"
                  />
                  <p className="hint" id="stripe-secret-key-hint">
                    {stripeKeyConfigured
                      ? 'A key is saved. Leave blank to keep it, or enter a new key to replace it.'
                      : 'Stored encrypted. The key is never shown again after saving.'}
                  </p>
                </div>
                <div className="field">
                  <div className="field-head">
                    <label htmlFor="stripe-webhook-secret">Stripe webhook secret</label>
                    <Badge tone={stripeWebhookConfigured ? 'good' : 'neutral'}>
                      {stripeWebhookConfigured ? 'Configured' : 'Not configured'}
                    </Badge>
                  </div>
                  <input
                    id="stripe-webhook-secret"
                    type="password"
                    name="stripe_webhook_secret"
                    autoComplete="off"
                    value={stripeWebhook}
                    onChange={(e) => setStripeWebhook(e.target.value)}
                    disabled={stripeBusy}
                    aria-describedby="stripe-webhook-secret-hint"
                  />
                  <p className="hint" id="stripe-webhook-secret-hint">
                    {stripeWebhookConfigured
                      ? 'A webhook secret is saved. Leave blank to keep it, or enter a new secret to replace it.'
                      : 'Used to verify payment events from Stripe. Never shown again after saving.'}
                  </p>
                </div>
                <div className="form-actions">
                  <button type="submit" className="btn btn-primary" disabled={stripeBusy}>
                    {stripeBusy ? 'Saving…' : 'Save Stripe settings'}
                  </button>
                </div>
              </form>
            </div>
          )}

          {tab === 'providers' && (
            <div role="tabpanel" id="panel-providers" aria-labelledby="tab-providers">
              <ProvidersSection orgId={orgId} />
            </div>
          )}

          {tab === 'mailbox' && (
            <div role="tabpanel" id="panel-mailbox" aria-labelledby="tab-mailbox">
              <MailboxSection orgId={orgId} />
            </div>
          )}

          {tab === 'discovery' && (
            <div role="tabpanel" id="panel-discovery" aria-labelledby="tab-discovery">
              <DiscoverySection orgId={orgId} />
            </div>
          )}

          {tab === 'dnc' && (
            <div role="tabpanel" id="panel-dnc" aria-labelledby="tab-dnc">
              <DncSection orgId={orgId} />
            </div>
          )}

          {tab === 'unmatched' && (
            <div role="tabpanel" id="panel-unmatched" aria-labelledby="tab-unmatched">
              <UnmatchedSection orgId={orgId} />
            </div>
          )}
        </div>
      )}
    </div>
  );
}