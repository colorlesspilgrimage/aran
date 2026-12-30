import { useCallback, useEffect, useState } from 'react';
import { api } from './api';
import type { MeResponse } from './api';
import Login from './pages/Login';
import OrgPicker from './pages/OrgPicker';
import CaseList from './pages/CaseList';
import CaseDetail from './pages/CaseDetail';
import NewInvoice from './pages/NewInvoice';
import LedgerMark from './components/LedgerMark';
import { roleLabel } from './format';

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
      // Clear local state regardless.
    }
    setSession(null);
    setRoute({ name: 'orgs' });
  }, []);

  if (!booted) {
    return (
      <main className="boot">
        <span className="boot-brand">
          <LedgerMark size={28} />
          aran
        </span>
        <span className="boot-bar" aria-hidden="true" />
        <span className="sr-only" role="status">
          Loading…
        </span>
      </main>
    );
  }

  if (!session) {
    return <Login onLoggedIn={handleLoggedIn} />;
  }

  const routeOrgId = route.name === 'orgs' ? null : route.orgId;
  const currentOrg = routeOrgId ? session.orgs.find((o) => o.id === routeOrgId) : undefined;
  const multipleOrgs = session.orgs.length > 1;
  const onCases = route.name === 'cases' || route.name === 'case' || route.name === 'new-invoice';

  return (
    <div className="shell">
      <aside className="rail">
        <div className="rail-brand">
          <LedgerMark size={26} />
          <div>
            <span className="brand-name">aran</span>
            <span className="brand-sub">Accounts receivable</span>
          </div>
        </div>

        {multipleOrgs ? (
          <div className="rail-org">
            <label className="rail-label" htmlFor="org-switch">
              Organization
            </label>
            <select
              id="org-switch"
              className="rail-select"
              value={routeOrgId ?? ''}
              onChange={(e) => {
                const id = e.target.value;
                setRoute(id ? { name: 'cases', orgId: id } : { name: 'orgs' });
              }}
            >
              <option value="">Choose an organization</option>
              {session.orgs.map((o) => (
                <option key={o.id} value={o.id}>
                  {o.name}
                </option>
              ))}
            </select>
            {currentOrg && <span className="rail-role">Your role: {roleLabel(currentOrg.role)}</span>}
          </div>
        ) : (
          <div className="rail-org">
            <span className="rail-label">Organization</span>
            <div className="rail-org-static">
              <span className="rail-org-name">
                {currentOrg?.name ?? session.orgs[0]?.name ?? 'No organization'}
              </span>
              {currentOrg && <span className="rail-role">Your role: {roleLabel(currentOrg.role)}</span>}
            </div>
          </div>
        )}

        {currentOrg && (
          <nav className="rail-nav" aria-label="Main">
            <button
              type="button"
              className="rail-nav-item"
              aria-current={onCases ? 'page' : undefined}
              onClick={() => setRoute({ name: 'cases', orgId: currentOrg.id })}
            >
              Cases
            </button>
          </nav>
        )}

        <div className="rail-foot">
          <div className="rail-user">
            <span className="rail-user-name">{session.user.name || session.user.email}</span>
            {session.user.name && <span className="rail-user-email">{session.user.email}</span>}
          </div>
          <button type="button" className="rail-logout" onClick={handleLogout}>
            Log out
          </button>
        </div>
      </aside>

      <main className="workspace">
        {route.name === 'orgs' && (
          <OrgPicker orgs={session.orgs} onSelect={(id) => setRoute({ name: 'cases', orgId: id })} />
        )}

        {route.name === 'cases' && (
          <CaseList
            orgId={route.orgId}
            onOpenCase={(caseId) => setRoute({ name: 'case', orgId: route.orgId, caseId })}
            onNewInvoice={() => setRoute({ name: 'new-invoice', orgId: route.orgId })}
          />
        )}

        {route.name === 'case' && (
          <CaseDetail
            orgId={route.orgId}
            caseId={route.caseId}
            onBack={() => setRoute({ name: 'cases', orgId: route.orgId })}
          />
        )}

        {route.name === 'new-invoice' && (
          <NewInvoice
            orgId={route.orgId}
            onCreated={(caseId) => setRoute({ name: 'case', orgId: route.orgId, caseId })}
            onCancel={() => setRoute({ name: 'cases', orgId: route.orgId })}
          />
        )}
      </main>
    </div>
  );
}
