import { Suspense, lazy, useCallback, useEffect, useState } from 'react';
import { api } from './api';
import type { MeResponse } from './api';
import Login from './pages/Login';
import LedgerMark from './components/LedgerMark';
import { roleLabel } from './format';
import type { Org } from './api';

const OrgPicker = lazy(() => import('./pages/OrgPicker'));
const CreateOrg = lazy(() => import('./pages/CreateOrg'));
const Dashboard = lazy(() => import('./pages/Dashboard'));
const ReportsPage = lazy(() => import('./pages/Reports'));
const CaseList = lazy(() => import('./pages/CaseList'));
const CaseDetail = lazy(() => import('./pages/CaseDetail'));
const NewInvoice = lazy(() => import('./pages/NewInvoice'));
const ImportPage = lazy(() => import('./pages/Import'));
const SettingsPage = lazy(() => import('./pages/Settings'));
const AcceptInvite = lazy(() => import('./pages/AcceptInvite'));

function RouteFallback() {
  return (
    <div className="page" aria-busy="true">
      <span className="sr-only" role="status">
        Loading page…
      </span>
    </div>
  );
}

type NavName = 'dashboard' | 'reports' | 'cases' | 'import' | 'settings';

type Route =
  | { name: 'orgs' }
  | { name: 'create-org' }
  | { name: 'dashboard'; orgId: string }
  | { name: 'reports'; orgId: string }
  | { name: 'cases'; orgId: string }
  | { name: 'case'; orgId: string; caseId: string }
  | { name: 'new-invoice'; orgId: string }
  | { name: 'import'; orgId: string }
  | { name: 'settings'; orgId: string };

const NAV_ITEMS: { name: NavName; label: string }[] = [
  { name: 'dashboard', label: 'Dashboard' },
  { name: 'reports', label: 'Reports' },
  { name: 'cases', label: 'Cases' },
  { name: 'import', label: 'Import' },
  { name: 'settings', label: 'Settings' },
];

function navRoute(name: NavName, orgId: string): Route {
  switch (name) {
    case 'dashboard':
      return { name: 'dashboard', orgId };
    case 'reports':
      return { name: 'reports', orgId };
    case 'cases':
      return { name: 'cases', orgId };
    case 'import':
      return { name: 'import', orgId };
    case 'settings':
      return { name: 'settings', orgId };
  }
}

function routeFor(me: MeResponse): Route {
  if (me.orgs.length === 0) {
    return { name: 'create-org' };
  }
  const first = me.orgs[0];
  if (me.orgs.length === 1 && first) {
    return { name: 'dashboard', orgId: first.id };
  }
  return { name: 'orgs' };
}

export default function App() {
  const [session, setSession] = useState<MeResponse | null>(null);
  const [booted, setBooted] = useState(false);
  const [route, setRoute] = useState<Route>({ name: 'orgs' });
  const [freshOrgId, setFreshOrgId] = useState<string | null>(null);
  const [inviteToken, setInviteToken] = useState<string | null>(() => {
    if (typeof window === 'undefined') return null;
    return new URLSearchParams(window.location.search).get('invite');
  });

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

  const handleOrgCreated = useCallback((org: Org, role: string) => {
    setSession((prev) =>
      prev
        ? {
            ...prev,
            orgs: [...prev.orgs.filter((o) => o.id !== org.id), { ...org, role }],
          }
        : prev,
    );
    setFreshOrgId(org.id);
    setRoute({ name: 'dashboard', orgId: org.id });
  }, []);

  const handleLogout = useCallback(async () => {
    try {
      await api.logout();
    } catch {
      // Clear local state regardless.
    }
    setSession(null);
    setFreshOrgId(null);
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

  const clearInvite = () => {
    setInviteToken(null);
    if (typeof window !== 'undefined') {
      window.history.replaceState(null, '', window.location.pathname);
    }
  };

  if (inviteToken) {
    return (
      <Suspense fallback={<RouteFallback />}>
        <AcceptInvite
          token={inviteToken}
          onAccepted={async (orgId) => {
            clearInvite();
            try {
              const me = await api.me();
              setSession(me);
              setRoute({ name: 'dashboard', orgId });
            } catch {
              setRoute({ name: 'orgs' });
            }
          }}
          onSkip={clearInvite}
        />
      </Suspense>
    );
  }

  const routeOrgId = route.name === 'orgs' || route.name === 'create-org' ? null : route.orgId;
  const currentOrg = routeOrgId ? session.orgs.find((o) => o.id === routeOrgId) : undefined;
  const multipleOrgs = session.orgs.length > 1;
  const activeNav: NavName | null =
    route.name === 'orgs' || route.name === 'create-org'
      ? null
      : route.name === 'case' || route.name === 'new-invoice'
        ? 'cases'
        : route.name;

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
                setRoute(id ? { name: 'dashboard', orgId: id } : { name: 'orgs' });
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
            {NAV_ITEMS.map((item) => (
              <button
                key={item.name}
                type="button"
                className="rail-nav-item"
                aria-current={activeNav === item.name ? 'page' : undefined}
                onClick={() => setRoute(navRoute(item.name, currentOrg.id))}
              >
                {item.label}
              </button>
            ))}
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
        <Suspense fallback={<RouteFallback />}>
          {route.name === 'orgs' && (
            <OrgPicker
              orgs={session.orgs}
              onSelect={(id) => setRoute({ name: 'dashboard', orgId: id })}
            />
          )}

          {route.name === 'create-org' && <CreateOrg onCreated={handleOrgCreated} />}

          {route.name === 'dashboard' && (
            <Dashboard
              key={route.orgId}
              orgId={route.orgId}
              onOpenCase={(caseId) => setRoute({ name: 'case', orgId: route.orgId, caseId })}
              onNewInvoice={() => setRoute({ name: 'new-invoice', orgId: route.orgId })}
              onViewCases={() => setRoute({ name: 'cases', orgId: route.orgId })}
              onOpenImport={() => setRoute({ name: 'import', orgId: route.orgId })}
              onOpenSettings={() => setRoute({ name: 'settings', orgId: route.orgId })}
              showOnboarding={freshOrgId === route.orgId}
            />
          )}

          {route.name === 'reports' && <ReportsPage key={route.orgId} orgId={route.orgId} />}

          {route.name === 'cases' && (
            <CaseList
              key={route.orgId}
              orgId={route.orgId}
              onOpenCase={(caseId) => setRoute({ name: 'case', orgId: route.orgId, caseId })}
              onNewInvoice={() => setRoute({ name: 'new-invoice', orgId: route.orgId })}
            />
          )}

          {route.name === 'case' && (
            <CaseDetail
              key={`${route.orgId}:${route.caseId}`}
              orgId={route.orgId}
              caseId={route.caseId}
              onBack={() => setRoute({ name: 'cases', orgId: route.orgId })}
            />
          )}

          {route.name === 'new-invoice' && (
            <NewInvoice
              key={route.orgId}
              orgId={route.orgId}
              onCreated={(caseId) => setRoute({ name: 'case', orgId: route.orgId, caseId })}
              onCancel={() => setRoute({ name: 'cases', orgId: route.orgId })}
            />
          )}

          {route.name === 'import' && <ImportPage key={route.orgId} orgId={route.orgId} />}

          {route.name === 'settings' && <SettingsPage key={route.orgId} orgId={route.orgId} />}
        </Suspense>
      </main>
    </div>
  );
}
