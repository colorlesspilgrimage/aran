import { useCallback, useEffect, useState } from 'react';
import { api } from './api';
import type { MeResponse } from './api';
import Login from './pages/Login';
import OrgPicker from './pages/OrgPicker';
import CaseList from './pages/CaseList';
import CaseDetail from './pages/CaseDetail';
import NewInvoice from './pages/NewInvoice';
import { formatLabel } from './format';

type Route =
  | { name: 'orgs' }
  | { name: 'cases'; orgId: string }
  | { name: 'case'; orgId: string; caseId: string }
  | { name: 'new-invoice'; orgId: string };

function routeFor(me: MeResponse): Route {
  const first = me.orgs[0];
  if (me.orgs.length === 1 && first) {
    return { name: 'cases', orgId: first.id };
  }
  return { name: 'orgs' };
}

export default function App() {
  const [session, setSession] = useState<MeResponse | null>(null);
  const [booted, setBooted] = useState(false);
  const [route, setRoute] = useState<Route>({ name: 'orgs' });

  useEffect(() => {
    let cancelled = false;
    api
      .me()
      .then((me) => {
        if (cancelled) return;
        setSession(me);
        setRoute(routeFor(me));
      })
      .catch(() => {
        // Not signed in (or backend unavailable): show the login screen.
      })
      .finally(() => {
        if (!cancelled) setBooted(true);
      });
    return () => {
      cancelled = true;
    };
  }, []);

  const handleLoggedIn = useCallback(async () => {
    const me = await api.me();
    setSession(me);
    setRoute(routeFor(me));
  }, []);

  const handleLogout = useCallback(async () => {
    try {
      await api.logout();
    } catch {
      // Clearing local state regardless.
    }
    setSession(null);
    setRoute({ name: 'orgs' });
  }, []);

  if (!booted) {
    return (
      <main className="auth-page">
        <p className="muted" role="status">
          Loading…
        </p>
      </main>
    );
  }

  if (!session) {
    return <Login onLoggedIn={handleLoggedIn} />;
  }

  const selectedOrg = route.name === 'orgs' ? undefined : session.orgs.find((o) => o.id === route.orgId);
  const orgId = route.name === 'orgs' ? null : route.orgId;

  return (
    <div className="app">
      <header className="topbar">
        <div className="topbar-left">
          <span className="brand">aran</span>
          {selectedOrg && (
            <span className="org-context">
              {selectedOrg.name} <span className="badge">{formatLabel(selectedOrg.role)}</span>
            </span>
          )}
        </div>
        <div className="topbar-right">
          <span className="muted">{session.user.name || session.user.email}</span>
          <button type="button" className="link" onClick={() => setRoute({ name: 'orgs' })}>
            Switch org
          </button>
          <button type="button" className="link" onClick={handleLogout}>
            Log out
          </button>
        </div>
      </header>

      {route.name === 'orgs' && (
        <OrgPicker
          orgs={session.orgs}
          onSelect={(id) => setRoute({ name: 'cases', orgId: id })}
        />
      )}

      {route.name === 'cases' && orgId && (
        <CaseList
          orgId={orgId}
          onOpenCase={(caseId) => setRoute({ name: 'case', orgId, caseId })}
          onNewInvoice={() => setRoute({ name: 'new-invoice', orgId })}
        />
      )}

      {route.name === 'case' && orgId && (
        <CaseDetail
          orgId={orgId}
          caseId={route.caseId}
          onBack={() => setRoute({ name: 'cases', orgId })}
        />
      )}

      {route.name === 'new-invoice' && orgId && (
        <NewInvoice
          orgId={orgId}
          onCreated={(caseId) => setRoute({ name: 'case', orgId, caseId })}
          onCancel={() => setRoute({ name: 'cases', orgId })}
        />
      )}
    </div>
  );
}
