import React, { useMemo, useState } from 'react';
import {
  Ban,
  ListFilter,
  MoreHorizontal,
  Pause,
  Play,
  Search,
  Square,
  Trash2,
  Unlock,
} from 'lucide-react';
import { Badge } from '../components/ui/badge';
import { Button } from '../components/ui/button';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '../components/ui/card';
import {
  ConsoleActionMenu,
  ConsoleDialog,
  ConsoleInput,
  ConsoleSelect,
  ConsoleSwitch,
  ConsoleTextarea,
  CopyButton,
} from '../components/primitives';
import type { BatchNodeStatusResponse, ControlAPI, NodeView, SandboxView } from '../api';

interface NodesPageProps {
  api: ControlAPI;
  nodes: NodeView[];
  sandboxes: SandboxView[];
  allUsers: boolean;
  onAllUsersChange: (v: boolean) => void;
  onRefresh: () => Promise<void>;
  onNotify: (msg: string, tone?: 'info' | 'error') => void;
}

export const NodesPage: React.FC<NodesPageProps> = ({
  api,
  nodes,
  sandboxes,
  allUsers,
  onAllUsersChange,
  onRefresh,
  onNotify,
}) => {
  const [kindFilter, setKindFilter] = useState('all');
  const [presenceFilter, setPresenceFilter] = useState('all');
  const [search, setSearch] = useState('');
  const [busyKey, setBusyKey] = useState('');
  const [batchOpen, setBatchOpen] = useState(false);
  const [batchText, setBatchText] = useState('');
  const [batchRes, setBatchRes] = useState<BatchNodeStatusResponse | null>(null);

  const filtered = useMemo(() => {
    const q = search.trim().toLowerCase();
    return nodes.filter((n) => {
      if (kindFilter !== 'all' && n.kind !== kindFilter) return false;
      if (presenceFilter !== 'all' && n.presence !== presenceFilter) return false;
      if (q) {
        const labels = Object.entries(n.labels ?? {}).map(([k, v]) => `${k}=${v}`).join(' ');
        const hay = `${n.nodeId} ${n.externalId ?? ''} ${n.displayName ?? ''} ${labels}`.toLowerCase();
        if (!hay.includes(q)) return false;
      }
      return true;
    });
  }, [nodes, kindFilter, presenceFilter, search]);

  const runAction = async (key: string, fn: () => Promise<unknown>, okMsg: string) => {
    setBusyKey(key);
    try {
      await fn();
      onNotify(okMsg, 'info');
      await onRefresh();
    } catch (err) {
      onNotify(err instanceof Error ? err.message : String(err), 'error');
    } finally {
      setBusyKey('');
    }
  };

  const runBatchStatus = async () => {
    const ids = batchText.split(/[\s,]+/).map((s) => s.trim()).filter(Boolean);
    if (ids.length === 0) {
      onNotify('Enter at least one nodeId or externalId', 'error');
      return;
    }
    try {
      const res = await api.batchNodeStatus({ nodeIds: ids, externalIds: ids });
      setBatchRes(res);
    } catch (err) {
      onNotify(err instanceof Error ? err.message : String(err), 'error');
    }
  };

  return (
    <div className="space-y-4">
      <Card>
        <CardHeader className="flex flex-col gap-3 lg:flex-row lg:items-center lg:justify-between">
          <div>
            <CardTitle>Mesh Nodes</CardTitle>
            <CardDescription>Filter by kind, presence, externalId, or labels; ban/unban or cascade-delete.</CardDescription>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <div className="w-36">
              <ConsoleSelect
                value={kindFilter}
                onValueChange={setKindFilter}
                options={[
                  { value: 'all', label: 'All Kinds' },
                  { value: 'desktop', label: 'desktop' },
                  { value: 'byo_server', label: 'byo_server' },
                  { value: 'cloud_sandbox', label: 'cloud_sandbox' },
                  { value: 'agent_sandbox', label: 'agent_sandbox' },
                ]}
              />
            </div>
            <div className="w-36">
              <ConsoleSelect
                value={presenceFilter}
                onValueChange={setPresenceFilter}
                options={[
                  { value: 'all', label: 'All Presence' },
                  { value: 'online', label: 'online' },
                  { value: 'suspended', label: 'suspended' },
                  { value: 'waking', label: 'waking' },
                  { value: 'offline', label: 'offline' },
                ]}
              />
            </div>
            <div className="relative w-56">
              <Search className="pointer-events-none absolute left-2.5 top-2 h-3.5 w-3.5 text-muted-foreground" />
              <ConsoleInput
                value={search}
                onChange={(e) => setSearch(e.target.value)}
                placeholder="nodeId / externalId / k=v"
                className="pl-8"
              />
            </div>
            <ConsoleSwitch checked={allUsers} onCheckedChange={onAllUsersChange} label="All tenant users" />
            <Button variant="outline" onClick={() => setBatchOpen(true)}>
              <ListFilter className="h-3.5 w-3.5" />
              Batch Status
            </Button>
          </div>
        </CardHeader>

        <CardContent>
          <div className="overflow-x-auto rounded-md border border-border">
            <table className="w-full border-collapse text-left text-xs">
              <thead>
                <tr className="border-b border-border bg-secondary/40 text-[11px] uppercase tracking-wider text-muted-foreground">
                  <th className="px-3 py-2.5 font-medium">Node / External ID</th>
                  <th className="px-3 py-2.5 font-medium">Kind</th>
                  <th className="px-3 py-2.5 font-medium">Presence</th>
                  <th className="px-3 py-2.5 font-medium">Capabilities &amp; Labels</th>
                  <th className="px-3 py-2.5 font-medium">Owner</th>
                  <th className="px-3 py-2.5 font-medium text-right">Actions</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-border">
                {filtered.length === 0 ? (
                  <tr>
                    <td colSpan={6} className="px-3 py-8 text-center text-muted-foreground">
                      No matching MeshNodes.
                    </td>
                  </tr>
                ) : (
                  filtered.map((n) => {
                    const rowKey = `${n.owner.tenantId}/${n.owner.userId}/${n.nodeId}`;
                    return (
                      <tr key={rowKey} className="hover:bg-accent/30 transition-colors">
                        <td className="px-3 py-2.5">
                          <div className="flex items-center gap-1.5 font-mono font-medium">
                            <span>{n.nodeId}</span>
                            <CopyButton text={n.nodeId} />
                          </div>
                          {n.externalId && (
                            <div className="mt-0.5 font-mono text-[11px] text-muted-foreground">
                              ext: {n.externalId}
                            </div>
                          )}
                          <div className="mt-0.5 font-mono text-[10px] text-muted-foreground/80">
                            {n.deviceNetId}
                          </div>
                        </td>
                        <td className="px-3 py-2.5">
                          <Badge variant={n.kind === 'cloud_sandbox' ? 'info' : n.kind === 'byo_server' ? 'purple' : n.kind === 'agent_sandbox' ? 'warning' : 'blue'}>
                            {n.kind}
                          </Badge>
                        </td>
                        <td className="px-3 py-2.5">
                          {n.banned ? (
                            <Badge variant="destructive">banned</Badge>
                          ) : (
                            <Badge variant={n.presence === 'online' ? 'success' : n.presence === 'suspended' ? 'warning' : 'outline'}>
                              {n.presence}
                            </Badge>
                          )}
                        </td>
                        <td className="px-3 py-2.5">
                          <div className="flex flex-wrap gap-1">
                            {(n.capabilities ?? []).map((c) => (
                              <Badge key={c} variant="info">{c}</Badge>
                            ))}
                            {Object.entries(n.labels ?? {}).map(([k, v]) => (
                              <Badge key={k}>{k}={v}</Badge>
                            ))}
                          </div>
                        </td>
                        <td className="px-3 py-2.5 font-mono text-muted-foreground">
                          {n.owner.tenantId}/{n.owner.userId}
                        </td>
                        <td className="px-3 py-2.5 text-right">
                          <div className="inline-flex items-center gap-1.5">
                            {n.banned ? (
                              <Button
                                size="sm"
                                variant="outline"
                                disabled={busyKey === `unban-${n.nodeId}`}
                                onClick={() =>
                                  void runAction(
                                    `unban-${n.nodeId}`,
                                    () => api.unbanNode(n.nodeId, n.owner.userId),
                                    `Unbanned ${n.nodeId}`,
                                  )
                                }
                              >
                                <Unlock className="h-3 w-3" /> Unban
                              </Button>
                            ) : (
                              <Button
                                size="sm"
                                variant="destructive"
                                disabled={busyKey === `ban-${n.nodeId}`}
                                onClick={() =>
                                  void runAction(
                                    `ban-${n.nodeId}`,
                                    () => api.banNode(n.nodeId, n.owner.userId),
                                    `Banned ${n.nodeId}`,
                                  )
                                }
                              >
                                <Ban className="h-3 w-3" /> Ban
                              </Button>
                            )}
                            <ConsoleActionMenu
                              trigger={
                                <Button size="icon" variant="ghost">
                                  <MoreHorizontal className="h-4 w-4" />
                                </Button>
                              }
                              items={[
                                {
                                  label: 'Cascade Delete Node',
                                  danger: true,
                                  onSelect: () =>
                                    void runAction(
                                      `del-${n.nodeId}`,
                                      () => api.deleteNode(n.nodeId, n.owner.userId),
                                      `Deleted ${n.nodeId}`,
                                    ),
                                },
                              ]}
                            />
                          </div>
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

      <Card>
        <CardHeader>
          <CardTitle>Managed Sandboxes</CardTitle>
          <CardDescription>Explicitly linked via SandboxRef / ExternalID with single-writer lease epochs.</CardDescription>
        </CardHeader>
        <CardContent>
          <div className="overflow-x-auto rounded-md border border-border">
            <table className="w-full border-collapse text-left text-xs">
              <thead>
                <tr className="border-b border-border bg-secondary/40 text-[11px] uppercase tracking-wider text-muted-foreground">
                  <th className="px-3 py-2.5 font-medium">Sandbox ID</th>
                  <th className="px-3 py-2.5 font-medium">Mapped Node ID</th>
                  <th className="px-3 py-2.5 font-medium">Desired / Observed</th>
                  <th className="px-3 py-2.5 font-medium">Placement</th>
                  <th className="px-3 py-2.5 font-medium text-right">Lifecycle</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-border">
                {sandboxes.length === 0 ? (
                  <tr>
                    <td colSpan={5} className="px-3 py-8 text-center text-muted-foreground">
                      No managed sandboxes.
                    </td>
                  </tr>
                ) : (
                  sandboxes.map((s) => (
                    <tr key={s.sandboxId} className="hover:bg-accent/30 transition-colors">
                      <td className="px-3 py-2.5 font-mono font-medium">{s.sandboxId}</td>
                      <td className="px-3 py-2.5 font-mono text-muted-foreground">{s.nodeId || '—'}</td>
                      <td className="px-3 py-2.5">
                        <div className="flex gap-1.5">
                          <Badge variant={s.desired === 'Active' ? 'success' : 'outline'}>{s.desired}</Badge>
                          <Badge variant="info">{s.observed}</Badge>
                        </div>
                      </td>
                      <td className="px-3 py-2.5 font-mono text-[11px] text-muted-foreground">
                        {s.pod || 'unplaced'} · slot {s.slot ?? 0} · e{s.leaseEpoch}
                      </td>
                      <td className="px-3 py-2.5 text-right">
                        <div className="inline-flex flex-wrap gap-1">
                          <Button
                            size="sm"
                            disabled={busyKey === `ensure-${s.sandboxId}`}
                            onClick={() =>
                              void runAction(`ensure-${s.sandboxId}`, () => api.sandboxAction(s.sandboxId, 'ensure'), `Woke ${s.sandboxId}`)
                            }
                          >
                            <Play className="h-3 w-3" /> Wake
                          </Button>
                          <Button
                            size="sm"
                            variant="outline"
                            disabled={busyKey === `suspend-${s.sandboxId}`}
                            onClick={() =>
                              void runAction(`suspend-${s.sandboxId}`, () => api.sandboxAction(s.sandboxId, 'suspend'), `Suspended ${s.sandboxId}`)
                            }
                          >
                            <Pause className="h-3 w-3" /> Suspend
                          </Button>
                          <Button
                            size="sm"
                            variant="outline"
                            disabled={busyKey === `stop-${s.sandboxId}`}
                            onClick={() =>
                              void runAction(`stop-${s.sandboxId}`, () => api.sandboxAction(s.sandboxId, 'stop'), `Stopped ${s.sandboxId}`)
                            }
                          >
                            <Square className="h-3 w-3" /> Stop
                          </Button>
                          <Button
                            size="sm"
                            variant="destructive"
                            disabled={busyKey === `revoke-${s.sandboxId}`}
                            onClick={() =>
                              void runAction(`revoke-${s.sandboxId}`, () => api.sandboxAction(s.sandboxId, 'revoke'), `Revoked ${s.sandboxId}`)
                            }
                          >
                            <Trash2 className="h-3 w-3" /> Revoke
                          </Button>
                        </div>
                      </td>
                    </tr>
                  ))
                )}
              </tbody>
            </table>
          </div>
        </CardContent>
      </Card>

      <ConsoleDialog
        open={batchOpen}
        onOpenChange={setBatchOpen}
        title="Batch Node Status Lookup"
        description="Calls POST /v1/nodes/batch-status across nodeIds and externalIds in one round-trip."
      >
        <div className="space-y-3">
          <ConsoleTextarea
            rows={3}
            value={batchText}
            onChange={(e) => setBatchText(e.target.value)}
            placeholder="Comma or newline separated IDs (e.g. asset-gpu-01, desk-1)"
          />
          <div className="flex justify-end">
            <Button onClick={() => void runBatchStatus()}>Run Batch Query</Button>
          </div>
          {batchRes && (
            <pre className="max-h-72 overflow-auto rounded-md border border-border bg-background p-3 font-mono text-[11px]">
              {JSON.stringify(batchRes, null, 2)}
            </pre>
          )}
        </div>
      </ConsoleDialog>
    </div>
  );
};
