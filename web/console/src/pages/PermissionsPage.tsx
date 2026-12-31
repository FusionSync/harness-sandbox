import React, { useState } from 'react';
import {
  CheckCircle2,
  FlaskConical,
  ShieldAlert,
  ShieldPlus,
  Trash2,
  XCircle,
  Zap,
} from 'lucide-react';
import { Badge } from '../components/ui/badge';
import { Button } from '../components/ui/button';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '../components/ui/card';
import { ConsoleInput, ConsoleSelect } from '../components/primitives';
import type { ControlAPI, PolicyBinding, PolicySimulateResponse, PrincipalRevokeResponse } from '../api';

interface PermissionsPageProps {
  api: ControlAPI;
  grants: PolicyBinding[];
  onRefresh: () => Promise<void>;
  onNotify: (msg: string, tone?: 'info' | 'error') => void;
}

const CAPABILITIES = [
  'connect',
  'session.read',
  'session.write',
  'files.read',
  'files.write',
  'terminal.exec',
  'settings.admin',
].map((v) => ({ value: v, label: v }));

export const PermissionsPage: React.FC<PermissionsPageProps> = ({
  api,
  grants,
  onRefresh,
  onNotify,
}) => {
  // Create Policy Binding state
  const [subjectType, setSubjectType] = useState('user');
  const [subjectId, setSubjectId] = useState('');
  const [preset, setPreset] = useState('collaborator');
  const [effect, setEffect] = useState('allow');
  const [nodeId, setNodeId] = useState('');
  const [externalId, setExternalId] = useState('');
  const [labelSelector, setLabelSelector] = useState('');
  const [externalRef, setExternalRef] = useState('');
  const [creating, setCreating] = useState(false);

  // Policy Simulator state
  const [simUser, setSimUser] = useState('');
  const [simGroups, setSimGroups] = useState('');
  const [simNodeId, setSimNodeId] = useState('');
  const [simExtId, setSimExtId] = useState('');
  const [simCap, setSimCap] = useState('connect');
  const [simProto, setSimProto] = useState('');
  const [simulating, setSimulating] = useState(false);
  const [simResult, setSimResult] = useState<PolicySimulateResponse | null>(null);

  // Sub-2s Kill Switch state
  const [killUser, setKillUser] = useState('');
  const [killJTI, setKillJTI] = useState('');
  const [killReason, setKillReason] = useState('');
  const [killing, setKilling] = useState(false);
  const [killResult, setKillResult] = useState<PrincipalRevokeResponse | null>(null);

  const handleCreate = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!subjectId.trim()) {
      onNotify('Subject ID is required', 'error');
      return;
    }
    setCreating(true);
    try {
      const body: Record<string, unknown> = {
        subject: { type: subjectType, id: subjectId.trim() },
        preset,
        effect,
      };
      if (nodeId.trim()) body.nodeId = nodeId.trim();
      if (externalId.trim()) body.externalId = externalId.trim();
      if (externalRef.trim()) body.externalRef = externalRef.trim();
      if (labelSelector.includes('=')) {
        const [k, v] = labelSelector.split('=');
        body.labels = { [k.trim()]: v.trim() };
      }
      await api.createGrant(body);
      onNotify('Policy binding created', 'info');
      setSubjectId('');
      setNodeId('');
      setExternalId('');
      setLabelSelector('');
      setExternalRef('');
      await onRefresh();
    } catch (err) {
      onNotify(err instanceof Error ? err.message : String(err), 'error');
    } finally {
      setCreating(false);
    }
  };

  const handleSimulate = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!simUser.trim()) {
      onNotify('Principal User ID is required', 'error');
      return;
    }
    setSimulating(true);
    try {
      const groups = simGroups.split(',').map((s) => s.trim()).filter(Boolean);
      const res = await api.simulatePolicy({
        principal: { userId: simUser.trim(), groups },
        nodeId: simNodeId.trim() || undefined,
        externalId: simExtId.trim() || undefined,
        capability: simCap,
        protocol: simProto.trim() || undefined,
      });
      setSimResult(res);
    } catch (err) {
      onNotify(err instanceof Error ? err.message : String(err), 'error');
    } finally {
      setSimulating(false);
    }
  };

  const handleKillSwitch = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!killUser.trim()) {
      onNotify('User ID is required for Kill Switch', 'error');
      return;
    }
    setKilling(true);
    try {
      const res = await api.revokePrincipal(killUser.trim(), {
        jti: killJTI.trim() || undefined,
        reason: killReason.trim() || undefined,
      });
      setKillResult(res);
      onNotify(`Revoked ${res.tenantId}/${res.userId}`, 'info');
    } catch (err) {
      onNotify(err instanceof Error ? err.message : String(err), 'error');
    } finally {
      setKilling(false);
    }
  };

  const handleRevokeGrant = async (id: string) => {
    try {
      await api.revokeGrant(id);
      onNotify(`Revoked binding ${id}`, 'info');
      await onRefresh();
    } catch (err) {
      onNotify(err instanceof Error ? err.message : String(err), 'error');
    }
  };

  return (
    <div className="space-y-4">
      <div className="grid gap-4 xl:grid-cols-2">
        <Card>
          <CardHeader>
            <CardTitle className="flex items-center gap-2">
              <ShieldPlus className="h-4 w-4 text-primary" />
              Create Policy Binding (4 One-Click Presets)
            </CardTitle>
            <CardDescription>
              Non-owner defaults to allowTerminal=false; monotonic preset ceiling prevents privilege escalation.
            </CardDescription>
          </CardHeader>
          <CardContent>
            <form onSubmit={(e) => void handleCreate(e)} className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <div className="space-y-1">
                <label className="text-[11px] font-medium text-muted-foreground">Subject Type</label>
                <ConsoleSelect
                  value={subjectType}
                  onValueChange={setSubjectType}
                  options={[
                    { value: 'user', label: 'user' },
                    { value: 'group', label: 'group' },
                    { value: 'role', label: 'role' },
                    { value: 'tenant', label: 'tenant' },
                    { value: 'service', label: 'service' },
                  ]}
                />
              </div>
              <div className="space-y-1">
                <label className="text-[11px] font-medium text-muted-foreground">Subject ID</label>
                <ConsoleInput value={subjectId} onChange={(e) => setSubjectId(e.target.value)} placeholder="bob or team-eng" />
              </div>
              <div className="space-y-1">
                <label className="text-[11px] font-medium text-muted-foreground">Preset</label>
                <ConsoleSelect
                  value={preset}
                  onValueChange={setPreset}
                  options={[
                    { value: 'viewer', label: 'viewer (read-only)' },
                    { value: 'collaborator', label: 'collaborator (rw, no term)' },
                    { value: 'agent_locked', label: 'agent_locked (app_locked)' },
                    { value: 'owner', label: 'owner (full)' },
                  ]}
                />
              </div>
              <div className="space-y-1">
                <label className="text-[11px] font-medium text-muted-foreground">Effect</label>
                <ConsoleSelect
                  value={effect}
                  onValueChange={setEffect}
                  options={[
                    { value: 'allow', label: 'allow' },
                    { value: 'deny', label: 'deny (Deny-Overrides)' },
                  ]}
                />
              </div>
              <div className="space-y-1">
                <label className="text-[11px] font-medium text-muted-foreground">Target Node ID</label>
                <ConsoleInput value={nodeId} onChange={(e) => setNodeId(e.target.value)} placeholder="desk-1" />
              </div>
              <div className="space-y-1">
                <label className="text-[11px] font-medium text-muted-foreground">Target External ID</label>
                <ConsoleInput value={externalId} onChange={(e) => setExternalId(e.target.value)} placeholder="asset-gpu-01" />
              </div>
              <div className="space-y-1">
                <label className="text-[11px] font-medium text-muted-foreground">Label Selector (k=v)</label>
                <ConsoleInput value={labelSelector} onChange={(e) => setLabelSelector(e.target.value)} placeholder="env=prod" />
              </div>
              <div className="space-y-1">
                <label className="text-[11px] font-medium text-muted-foreground">ExternalRef (L2 idempotent)</label>
                <ConsoleInput value={externalRef} onChange={(e) => setExternalRef(e.target.value)} placeholder="crm-share-42" />
              </div>
              <div className="sm:col-span-2 flex justify-end pt-1">
                <Button type="submit" disabled={creating}>
                  {creating ? 'Creating…' : 'Create Binding'}
                </Button>
              </div>
            </form>
          </CardContent>
        </Card>

        <Card>
          <CardHeader>
            <CardTitle className="flex items-center gap-2">
              <FlaskConical className="h-4 w-4 text-primary" />
              Real-Time Policy Simulator
            </CardTitle>
            <CardDescription>
              Test any (Principal, Target Node, Capability, Protocol) tuple against ChainAuthorizer.
            </CardDescription>
          </CardHeader>
          <CardContent className="space-y-4">
            <form onSubmit={(e) => void handleSimulate(e)} className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <div className="space-y-1">
                <label className="text-[11px] font-medium text-muted-foreground">User ID</label>
                <ConsoleInput value={simUser} onChange={(e) => setSimUser(e.target.value)} placeholder="bob" />
              </div>
              <div className="space-y-1">
                <label className="text-[11px] font-medium text-muted-foreground">Groups (CSV)</label>
                <ConsoleInput value={simGroups} onChange={(e) => setSimGroups(e.target.value)} placeholder="team-eng,oncall" />
              </div>
              <div className="space-y-1">
                <label className="text-[11px] font-medium text-muted-foreground">Target Node ID</label>
                <ConsoleInput value={simNodeId} onChange={(e) => setSimNodeId(e.target.value)} placeholder="desk-1" />
              </div>
              <div className="space-y-1">
                <label className="text-[11px] font-medium text-muted-foreground">Target External ID</label>
                <ConsoleInput value={simExtId} onChange={(e) => setSimExtId(e.target.value)} placeholder="asset-gpu-01" />
              </div>
              <div className="space-y-1">
                <label className="text-[11px] font-medium text-muted-foreground">Capability</label>
                <ConsoleSelect value={simCap} onValueChange={setSimCap} options={CAPABILITIES} />
              </div>
              <div className="space-y-1">
                <label className="text-[11px] font-medium text-muted-foreground">Protocol (optional)</label>
                <ConsoleInput value={simProto} onChange={(e) => setSimProto(e.target.value)} placeholder="dsh.v2 or tcp" />
              </div>
              <div className="sm:col-span-2 flex justify-end pt-1">
                <Button type="submit" disabled={simulating}>
                  {simulating ? 'Evaluating…' : 'Simulate Decision'}
                </Button>
              </div>
            </form>

            {simResult && (
              <div
                className={
                  simResult.allowed
                    ? 'rounded-lg border border-emerald-500/40 bg-emerald-500/10 p-3.5 space-y-2.5'
                    : 'rounded-lg border border-rose-500/40 bg-rose-500/10 p-3.5 space-y-2.5'
                }
              >
                <div className="flex items-center justify-between gap-2">
                  <div className="flex items-center gap-2 font-semibold text-sm">
                    {simResult.allowed ? (
                      <CheckCircle2 className="h-4 w-4 text-emerald-500" />
                    ) : (
                      <XCircle className="h-4 w-4 text-rose-500" />
                    )}
                    <span className={simResult.allowed ? 'text-emerald-600 dark:text-emerald-400' : 'text-rose-600 dark:text-rose-400'}>
                      {simResult.allowed ? 'ALLOWED' : 'DENIED'}
                    </span>
                  </div>
                  <div className="flex items-center gap-1.5">
                    <Badge variant="outline">source={simResult.source}</Badge>
                    {simResult.preset && <Badge variant="info">{simResult.preset}</Badge>}
                  </div>
                </div>
                <p className="text-xs text-foreground/90">{simResult.reason}</p>
                <div className="grid grid-cols-2 gap-2 text-[11px] font-mono">
                  <div>matchedRule: <span className="font-semibold">{simResult.matchedRule || '—'}</span></div>
                  <div>role: <span className="font-semibold">{simResult.role || '—'}</span></div>
                  <div>allowTerminal: <span className="font-semibold">{String(simResult.allowTerminal)}</span></div>
                  <div>decisionId: <span className="font-semibold">{simResult.decisionId}</span></div>
                </div>
                {(simResult.capabilities?.length ?? 0) > 0 && (
                  <div className="flex flex-wrap gap-1 pt-1">
                    {simResult.capabilities!.map((c) => (
                      <Badge key={c} variant="info">{c}</Badge>
                    ))}
                  </div>
                )}
              </div>
            )}
          </CardContent>
        </Card>
      </div>

      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2">
            <Zap className="h-4 w-4 text-rose-500" />
            Sub-2s Principal Kill Switch
          </CardTitle>
          <CardDescription>
            Monotonically advances revoked_before[tenant:user], overrides unexpired JWTs, and kicks active WS &amp; proxy sessions.
          </CardDescription>
        </CardHeader>
        <CardContent className="space-y-3">
          <form onSubmit={(e) => void handleKillSwitch(e)} className="flex flex-wrap items-center gap-2">
            <div className="w-48">
              <ConsoleInput value={killUser} onChange={(e) => setKillUser(e.target.value)} placeholder="User ID (e.g. bob)" />
            </div>
            <div className="w-48">
              <ConsoleInput value={killJTI} onChange={(e) => setKillJTI(e.target.value)} placeholder="Optional JWT jti" />
            </div>
            <div className="w-56">
              <ConsoleInput value={killReason} onChange={(e) => setKillReason(e.target.value)} placeholder="Reason (offboarding)" />
            </div>
            <Button type="submit" variant="destructive" disabled={killing}>
              <ShieldAlert className="h-3.5 w-3.5" />
              {killing ? 'Revoking…' : 'Revoke User (<2s)'}
            </Button>
          </form>

          {killResult && (
            <div className="rounded-md border border-amber-500/40 bg-amber-500/10 p-3 text-xs font-mono">
              Revoked <strong>{killResult.tenantId}/{killResult.userId}</strong> at {killResult.revokedBefore} ·
              kicked {killResult.disconnectedSignals} WS channels · closed {killResult.closedProxies} proxy streams
            </div>
          )}
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>Active Policy Bindings &amp; Grants</CardTitle>
        </CardHeader>
        <CardContent>
          <div className="overflow-x-auto rounded-md border border-border">
            <table className="w-full border-collapse text-left text-xs">
              <thead>
                <tr className="border-b border-border bg-secondary/40 text-[11px] uppercase tracking-wider text-muted-foreground">
                  <th className="px-3 py-2.5 font-medium">ID / ExternalRef</th>
                  <th className="px-3 py-2.5 font-medium">Subject</th>
                  <th className="px-3 py-2.5 font-medium">Resource Selector</th>
                  <th className="px-3 py-2.5 font-medium">Preset / Effect</th>
                  <th className="px-3 py-2.5 font-medium">Source</th>
                  <th className="px-3 py-2.5 font-medium text-right">Actions</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-border">
                {grants.length === 0 ? (
                  <tr>
                    <td colSpan={6} className="px-3 py-8 text-center text-muted-foreground">
                      No active policy bindings.
                    </td>
                  </tr>
                ) : (
                  grants.map((g) => {
                    const subj = g.subject
                      ? `${g.subject.type}:${g.subject.id}`
                      : `user:${g.grantee?.UserID ?? ''}`;
                    const sel = g.selector
                      ? g.selector.externalId || g.selector.nodeKey?.NodeID || JSON.stringify(g.selector.labels ?? {})
                      : g.resource?.NodeID ?? '—';
                    return (
                      <tr key={g.id} className="hover:bg-accent/30 transition-colors">
                        <td className="px-3 py-2.5 font-mono">
                          <div>{g.id}</div>
                          {g.externalRef && (
                            <div className="text-[10px] text-muted-foreground">ref: {g.externalRef}</div>
                          )}
                        </td>
                        <td className="px-3 py-2.5">
                          <Badge variant="blue">{subj}</Badge>
                        </td>
                        <td className="px-3 py-2.5 font-mono text-muted-foreground">{sel}</td>
                        <td className="px-3 py-2.5">
                          <div className="flex gap-1">
                            <Badge variant="info">{g.preset || g.role}</Badge>
                            <Badge variant={g.effect === 'deny' ? 'destructive' : 'success'}>
                              {g.effect || 'allow'}
                            </Badge>
                          </div>
                        </td>
                        <td className="px-3 py-2.5">
                          <Badge variant="outline">{g.source || 'local'}</Badge>
                        </td>
                        <td className="px-3 py-2.5 text-right">
                          <Button size="sm" variant="destructive" onClick={() => void handleRevokeGrant(g.id)}>
                            <Trash2 className="h-3 w-3" /> Revoke
                          </Button>
                        </td>
                      </tr>
                    );
                  })
                )}
              </tbody>
            </table>
          </div>
        </CardContent>
      </Card>
    </div>
  );
};
