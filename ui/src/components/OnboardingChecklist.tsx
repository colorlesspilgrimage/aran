import { useState } from 'react';

interface OnboardingChecklistProps {
  orgId: string;
  onImport: () => void;
  onSettings: () => void;
}

function dismissKey(orgId: string): string {
  return `aran:onboarding-dismissed:${orgId}`;
}

export default function OnboardingChecklist({
  orgId,
  onImport,
  onSettings,
}: OnboardingChecklistProps) {
  const [dismissed, setDismissed] = useState(() => {
    try {
      return window.localStorage.getItem(dismissKey(orgId)) === '1';
    } catch {
      return false;
    }
  });

  if (dismissed) return null;

  function handleDismiss() {
    try {
      window.localStorage.setItem(dismissKey(orgId), '1');
    } catch {
      // Storage is unavailable; hide for this session anyway.
    }
    setDismissed(true);
  }

  return (
    <section className="panel panel-pad onboarding" aria-labelledby="onboarding-heading">
      <div className="panel-head">
        <h2 className="panel-title" id="onboarding-heading">
          Getting started
        </h2>
        <button type="button" className="btn btn-quiet btn-small" onClick={handleDismiss}>
          Dismiss
        </button>
      </div>
      <ol className="onboarding-list">
        <li className="onboarding-item">
          <span className="onboarding-step">1</span>
          <span className="onboarding-text">Import invoices</span>
          <button type="button" className="link-btn" onClick={onImport}>
            Open import
          </button>
        </li>
        <li className="onboarding-item">
          <span className="onboarding-step">2</span>
          <span className="onboarding-text">Set organisation details</span>
          <button type="button" className="link-btn" onClick={onSettings}>
            Open settings
          </button>
        </li>
        <li className="onboarding-item">
          <span className="onboarding-step">3</span>
          <span className="onboarding-text">Connect a mailbox or LLM</span>
          <button type="button" className="link-btn" onClick={onSettings}>
            Connect mailbox or LLM
          </button>
        </li>
      </ol>
    </section>
  );
}
