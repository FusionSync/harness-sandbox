import React from 'react';
import {
  Activity,
  Cpu,
  Layers,
  Network,
  Server,
  ShieldCheck,
} from 'lucide-react';
import { Badge } from '../components/ui/badge';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '../components/ui/card';
import type { AutoscaleSummary, NodeKind, NodeView, PolicyBinding, SandboxView, TopologyResponse } from '../api';

interface OverviewPageProps {
  nodes: NodeView[];
  sandboxes: SandboxView[];
  grants: PolicyBinding[];
  topology: TopologyResponse;
  autoscale: AutoscaleSummary | null;
}

const KIND_SPECS: Array<{ kind: NodeKind; label: string; barClass: string }> = [
  { kind: 'desktop', label: 'Desktop', barClass: 'bg-blue-500' },
  { kind: 'byo_server', label: 'BYO Server', barClass: 'bg-violet-500' },
  { kind: 'cloud_sandbox', label: 'Cloud Sandbox', barClass: 'bg-cyan-500' },
  { kind: 'agent_sandbox', label: 'Agent Sandbox', barClass: 'bg-amber-500' },
];

const TIER_ROWS: Array<{
  tier: string;
  variant: 'info' | 'success' | 'warning' | 'purple';
  detail: string;
}> = [
  {
    tier: 'L0 Local',
    variant: 'info',
    detail: 'Builtin API keys, one-time --pair enrollment, local user/group/label policies & 4 presets.',
  },
  {
    tier: 'L1 Zero-Callback JWT',
    variant: 'success',
    detail: 'Verify JWKS/OIDC claims (groups, display_meta, peer_grants) locally with zero backend callbacks.',
  },
  {
    tier: 'L2 Push + Kill Switch',
    variant: 'warning',
    detail: 'Idempotent externalRef upsert/delete + sub-2s principal revocation overriding unexpired JWTs.',
  },
  {
    tier: 'L3 Policy Webhook',
    variant: 'purple',
    detail: 'Optional <=1.5s HMAC-SHA256 webhook with SSRF guard, Fail-Closed & 60s self-device SWR grace.',
  },
];

export const OverviewPage: React.FC<OverviewPageProps> = ({
  nodes,
  sandboxes,
  grants,
  topology,
  autoscale,
}) => {
  const totalNodes = nodes.length;
  const onlineNodes = nodes.filter((n) => n.presence === 'online' && !n.banned).length;
  const bannedNodes = nodes.filter((n) => n.banned).length;
  const activeSandboxes = sandboxes.filter((s) => s.desired === 'Active').length;
  const liveEdges = topology.edges.length;
  const wsOnline = topology.connectedNodes?.length ?? 0;

  return (
    <div className="space-y-4">
      <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
        <Card>
          <CardHeader className="flex flex-row items-center justify-between space-y-0 pb-2">
            <CardTitle className="text-xs font-medium text-muted-foreground">Total MeshNodes</CardTitle>
            <Server className="h-4 w-4 text-muted-foreground" />
          </CardHeader>
          <CardContent>
            <div className="font-mono text-2xl font-bold">{totalNodes}</div>
            <p className="mt-1 text-xs text-muted-foreground">
              <span className="text-emerald-500 font-medium">{onlineNodes} online</span> · {bannedNodes} banned
            </p>
          </CardContent>
        </Card>

        <Card>
          <CardHeader className="flex flex-row items-center justify-between space-y-0 pb-2">
            <CardTitle className="text-xs font-medium text-muted-foreground">Active Sandboxes</CardTitle>
            <Cpu className="h-4 w-4 text-muted-foreground" />
          </CardHeader>
          <CardContent>
            <div className="font-mono text-2xl font-bold">{activeSandboxes}</div>
            <p className="mt-1 text-xs text-muted-foreground">{sandboxes.length} total managed intents</p>
          </CardContent>
        </Card>

        <Card>
          <CardHeader className="flex flex-row items-center justify-between space-y-0 pb-2">
            <CardTitle className="text-xs font-medium text-muted-foreground">Policy Bindings</CardTitle>
            <ShieldCheck className="h-4 w-4 text-muted-foreground" />
          </CardHeader>
          <CardContent>
            <div className="flex items-center gap-2">
              <span className="font-mono text-2xl font-bold">{grants.length}</span>
              <Badge variant="destructive">Deny-Overrides</Badge>
            </div>
            <p className="mt-1 text-xs text-muted-foreground">Revocation &gt; Push &gt; JWT &gt; Local</p>
          </CardContent>
        </Card>

        <Card>
          <CardHeader className="flex flex-row items-center justify-between space-y-0 pb-2">
            <CardTitle className="text-xs font-medium text-muted-foreground">Live Interconnect</CardTitle>
            <Network className="h-4 w-4 text-muted-foreground" />
          </CardHeader>
          <CardContent>
            <div className="font-mono text-2xl font-bold">{liveEdges}</div>
            <p className="mt-1 text-xs text-muted-foreground">{wsOnline} active WS signaling channels</p>
          </CardContent>
        </Card>
      </div>

      <div className="grid gap-4 lg:grid-cols-2">
        <Card>
          <CardHeader>
            <CardTitle className="flex items-center gap-2">
              <Layers className="h-4 w-4 text-primary" />
              Unified 4-Kind Node Distribution
            </CardTitle>
            <CardDescription>Dual-anchor mapped across externalId and cryptographic deviceNetId</CardDescription>
          </CardHeader>
          <CardContent className="space-y-3">
            {KIND_SPECS.map(({ kind, label, barClass }) => {
              const count = nodes.filter((n) => n.kind === kind).length;
              const pct = totalNodes > 0 ? Math.round((count / totalNodes) * 100) : 0;
              return (
                <div key={kind} className="space-y-1">
                  <div className="flex items-center justify-between text-xs">
                    <span className="font-medium">
                      {label} <span className="ml-1 font-mono text-[11px] text-muted-foreground">{kind}</span>
                    </span>
                    <span className="font-mono text-muted-foreground">{count}</span>
                  </div>
                  <div className="h-2 w-full overflow-hidden rounded-full bg-secondary">
                    <div className={`h-full rounded-full transition-all ${barClass}`} style={{ width: `${pct}%` }} />
                  </div>
                </div>
              );
            })}
          </CardContent>
        </Card>

        <Card>
          <CardHeader>
            <CardTitle className="flex items-center gap-2">
              <ShieldCheck className="h-4 w-4 text-primary" />
              4-Tier Progressive Permission Ladder
            </CardTitle>
            <CardDescription>Unified ChainAuthorizer enforcing monotonic non-amplification</CardDescription>
          </CardHeader>
          <CardContent className="space-y-2">
            {TIER_ROWS.map((row) => (
              <div
                key={row.tier}
                className="flex flex-col gap-1.5 rounded-md border border-border bg-secondary/30 p-2.5 sm:flex-row sm:items-center sm:gap-3"
              >
                <Badge variant={row.variant} className="w-fit shrink-0">{row.tier}</Badge>
                <span className="text-xs text-muted-foreground">{row.detail}</span>
              </div>
            ))}
          </CardContent>
        </Card>
      </div>

      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2">
            <Activity className="h-4 w-4 text-primary" />
            Supervisor Pool &amp; KEDA Autoscale Watermark
          </CardTitle>
        </CardHeader>
        <CardContent>
          <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
            {[
              { label: 'Total Slots', value: autoscale?.slotsTotal ?? 0 },
              { label: 'Used Slots', value: autoscale?.slotsUsed ?? 0 },
              { label: 'Warm Slots', value: autoscale?.slotsWarm ?? 0 },
              { label: 'Desired Replicas', value: autoscale?.desiredReplicas ?? 0 },
            ].map((item) => (
              <div key={item.label} className="rounded-md border border-border bg-secondary/30 p-3">
                <div className="text-[11px] text-muted-foreground">{item.label}</div>
                <div className="mt-1 font-mono text-xl font-semibold">{item.value}</div>
              </div>
            ))}
          </div>
        </CardContent>
      </Card>
    </div>
  );
};
