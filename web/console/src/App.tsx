import React, { useCallback, useEffect, useMemo, useState } from 'react';
import {
  AlertCircle,
  CheckCircle2,
  KeyRound,
  LayoutDashboard,
  Moon,
  Network,
  RefreshCw,
  Server,
  ShieldCheck,
  Sun,
} from 'lucide-react';
import { Button } from './components/ui/button';
import { ConsoleInput, ConsoleTooltip, ConsoleTooltipProvider } from './components/primitives';
import { cn } from './lib/utils';
import {
  ControlAPI,
  type AutoscaleSummary,
  type NodeView,
  type PolicyBinding,
  type SandboxView,
  type TopologyResponse,
} from './api';
import { OverviewPage } from './pages/OverviewPage';
import { TopologyPage } from './pages/TopologyPage';
import { NodesPage } from './pages/NodesPage';
import { PermissionsPage } from './pages/PermissionsPage';
import { PairingPage } from './pages/PairingPage';

type PageKey = 'overview' | 'topology' | 'nodes' | 'permissions' | 'pairing';

const NAV_ITEMS: Array<{ key: PageKey; label: string; icon: React.ComponentType<{ className?: string }> }> = [
  { key: 'overview', label: 'Overview', icon: LayoutDashboard },
  { key: 'topology', label: 'Topology', icon: Network },
  { key: 'nodes', label: 'Nodes & Sandboxes', icon: Server },
  { key: 'permissions', label: 'Permissions & Simulator', icon: ShieldCheck },
  { key: 'pairing', label: 'Pairing & Quickstart', icon: KeyRound },
];

export const App: React.FC = () => {
  const [darkMode, setDarkMode] = useState<boolean>(true);
  const [page, setPage] = useState<PageKey>('overview');
  const [tokenInput, setTokenInput] = useState<string>(() => sessionStorage.getItem('harness_console_token') ?? '');
  const [activeToken, setActiveToken] = useState<string>(() => sessionStorage.getItem('harness_console_token') ?? '');
  const [allUsers, setAllUsers] = useState<boolean>(true);
  const [healthy, setHealthy] = useState<boolean | null>(null);
  const [loading, setLoading] = useState<boolean>(false);
  const [notice, setNotice] = useState<{ text: string; tone: 'info' | 'error' } | null>(null);

  const [nodes, setNodes] = useState<NodeView[]>([]);
  const [sandboxes, setSandboxes] = useState<SandboxView[]>([]);
  const [grants, setGrants] = useState<PolicyBinding[]>([]);
  const [topology, setTopology] = useState<TopologyResponse>({
    nodes: [],
    edges: [],
    connectedNodes: [],
    generatedAt: '',
  });
  const [autoscale, setAutoscale] = useState<AutoscaleSummary | null>(null);

  useEffect(() => {
    document.documentElement.classList.toggle('dark', darkMode);
  }, [darkMode]);

  const notify = useCallback((text: string, tone: 'info' | 'error' = 'info') => {
    setNotice({ text, tone });
  }, []);

  const api = useMemo(() => new ControlAPI(() => activeToken), [activeToken]);

  const refreshAll = useCallback(async () => {
    setLoading(true);
    const ok = await api.healthz();
    setHealthy(ok);

    if (!activeToken.trim()) {
      setLoading(false);
      return;
    }

    try {
      const [nRes, sbRes, gRes, tRes, aRes] = await Promise.all([
        api.listNodes(allUsers),
        api.listSandboxes(),
        api.listGrants(),
        api.topology(),
        api.autoscaleSummary().catch(() => null),
      ]);
      setNodes(nRes.nodes ?? []);
      setSandboxes(sbRes.sandboxes ?? []);
      setGrants(gRes.grants ?? []);
      setTopology(tRes);
      setAutoscale(aRes);
    } catch (err) {
      notify(err instanceof Error ? err.message : String(err), 'error');
    } finally {
      setLoading(false);
    }
  }, [api, activeToken, allUsers, notify]);

  useEffect(() => {
    void refreshAll();
  }, [refreshAll]);

  const handleConnect = () => {
    const trimmed = tokenInput.trim();
    sessionStorage.setItem('harness_console_token', trimmed);
    setActiveToken(trimmed);
    if (trimmed) {
      notify('Connected with Bearer credential', 'info');
    }
  };

  const activeNav = NAV_ITEMS.find((n) => n.key === page);

  return (
    <ConsoleTooltipProvider>
      <div className="flex min-h-screen bg-background text-foreground">
        {/* Sidebar */}
        <aside className="hidden w-60 shrink-0 flex-col border-r border-border bg-card md:flex">
          <div className="flex items-center gap-2.5 border-b border-border px-4 py-3.5">
            <div className="flex h-7 w-7 items-center justify-center rounded-md bg-primary font-mono text-xs font-bold text-primary-foreground">
              HS
            </div>
            <div className="min-w-0">
              <div className="truncate text-sm font-semibold tracking-tight">harness-control</div>
              <div className="truncate text-[10px] text-muted-foreground">Mesh · Sandbox · Policy</div>
            </div>
          </div>

          <nav className="flex-1 space-y-1 p-2.5">
            {NAV_ITEMS.map(({ key, label, icon: Icon }) => {
              const active = page === key;
              return (
                <button
                  key={key}
                  type="button"
                  onClick={() => setPage(key)}
                  className={cn(
                    'flex w-full items-center gap-2.5 rounded-md px-3 py-2 text-left text-xs font-medium transition-colors',
                    active
                      ? 'bg-accent text-foreground shadow-sm'
                      : 'text-muted-foreground hover:bg-accent/50 hover:text-foreground',
                  )}
                >
                  <Icon className={cn('h-4 w-4', active ? 'text-primary' : 'text-muted-foreground')} />
                  <span>{label}</span>
                </button>
              );
            })}
          </nav>

          <div className="border-t border-border p-3 space-y-1.5">
            <div className="flex items-center gap-2 text-xs">
              <span
                className={cn(
                  'h-2 w-2 rounded-full',
                  healthy === null ? 'bg-amber-400' : healthy ? 'bg-emerald-500' : 'bg-rose-500',
                )}
              />
              <span className="text-muted-foreground">
                {healthy === null ? 'Checking /healthz' : healthy ? 'Control Plane Healthy' : 'Unreachable'}
              </span>
            </div>
            <div className="font-mono text-[10px] text-muted-foreground/80">
              Single-binary UI · Pure /v1/*
            </div>
          </div>
        </aside>

        {/* Main Column */}
        <div className="flex min-w-0 flex-1 flex-col">
          <header className="sticky top-0 z-20 flex flex-wrap items-center justify-between gap-3 border-b border-border bg-card/90 px-5 py-3 backdrop-blur">
            <div className="flex items-center gap-3">
              <h1 className="text-sm font-semibold tracking-tight">{activeNav?.label}</h1>
              {/* Mobile quick page switcher */}
              <div className="flex items-center gap-1 md:hidden">
                {NAV_ITEMS.map(({ key, icon: Icon, label }) => (
                  <Button
                    key={key}
                    size="icon"
                    variant={page === key ? 'secondary' : 'ghost'}
                    onClick={() => setPage(key)}
                    title={label}
                  >
                    <Icon className="h-3.5 w-3.5" />
                  </Button>
                ))}
              </div>
            </div>

            <div className="flex flex-wrap items-center gap-2">
              <div className="w-56 sm:w-72">
                <ConsoleInput
                  type="password"
                  value={tokenInput}
                  onChange={(e) => setTokenInput(e.target.value)}
                  onKeyDown={(e) => {
                    if (e.key === 'Enter') handleConnect();
                  }}
                  placeholder="Paste Bearer API Key or JWT"
                  autoComplete="off"
                />
              </div>
              <Button onClick={handleConnect}>Connect</Button>
              <ConsoleTooltip tip="Refresh /v1/* state">
                <Button variant="outline" size="icon" onClick={() => void refreshAll()} disabled={loading}>
                  <RefreshCw className={cn('h-3.5 w-3.5', loading && 'animate-spin')} />
                </Button>
              </ConsoleTooltip>
              <ConsoleTooltip tip={darkMode ? 'Switch to Light Mode' : 'Switch to Dark Mode'}>
                <Button variant="outline" size="icon" onClick={() => setDarkMode((d) => !d)}>
                  {darkMode ? <Sun className="h-3.5 w-3.5" /> : <Moon className="h-3.5 w-3.5" />}
                </Button>
              </ConsoleTooltip>
            </div>
          </header>

          <main className="flex-1 space-y-4 p-5">
            {!activeToken.trim() && (
              <div className="flex items-center gap-2.5 rounded-lg border border-cyan-500/30 bg-cyan-500/10 px-4 py-2.5 text-xs text-cyan-700 dark:text-cyan-300">
                <AlertCircle className="h-4 w-4 shrink-0" />
                <span>
                  This embedded console consumes exclusively public <code>/v1/*</code> APIs. Paste an API Key or JWT in the top bar and click <strong>Connect</strong>.
                </span>
              </div>
            )}

            {notice && (
              <div
                className={cn(
                  'flex items-center justify-between gap-2 rounded-lg border px-4 py-2.5 text-xs',
                  notice.tone === 'error'
                    ? 'border-rose-500/40 bg-rose-500/10 text-rose-600 dark:text-rose-400'
                    : 'border-emerald-500/40 bg-emerald-500/10 text-emerald-700 dark:text-emerald-300',
                )}
              >
                <div className="flex items-center gap-2">
                  {notice.tone === 'error' ? (
                    <AlertCircle className="h-4 w-4 shrink-0" />
                  ) : (
                    <CheckCircle2 className="h-4 w-4 shrink-0" />
                  )}
                  <span>{notice.text}</span>
                </div>
                <button
                  type="button"
                  onClick={() => setNotice(null)}
                  className="text-[11px] opacity-75 hover:opacity-100"
                >
                  Dismiss
                </button>
              </div>
            )}

            {page === 'overview' && (
              <OverviewPage
                nodes={nodes}
                sandboxes={sandboxes}
                grants={grants}
                topology={topology}
                autoscale={autoscale}
              />
            )}
            {page === 'topology' && <TopologyPage topology={topology} darkMode={darkMode} />}
            {page === 'nodes' && (
              <NodesPage
                api={api}
                nodes={nodes}
                sandboxes={sandboxes}
                allUsers={allUsers}
                onAllUsersChange={setAllUsers}
                onRefresh={refreshAll}
                onNotify={notify}
              />
            )}
            {page === 'permissions' && (
              <PermissionsPage api={api} grants={grants} onRefresh={refreshAll} onNotify={notify} />
            )}
            {page === 'pairing' && <PairingPage api={api} onNotify={notify} />}
          </main>
        </div>
      </div>
    </ConsoleTooltipProvider>
  );
};

export default App;
