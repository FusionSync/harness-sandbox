import React, { useEffect, useMemo, useRef, useState } from 'react';
import { Graph } from '@antv/x6';
import { Maximize2, ZoomIn, ZoomOut } from 'lucide-react';
import { Badge } from '../components/ui/badge';
import { Button } from '../components/ui/button';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '../components/ui/card';
import { ConsoleDialog, CopyButton } from '../components/primitives';
import type { NodeKind, NodeView, TopologyResponse } from '../api';

interface TopologyPageProps {
  topology: TopologyResponse;
  darkMode: boolean;
}

const KIND_ACCENT: Record<NodeKind, string> = {
  desktop: '#3b82f6',
  byo_server: '#8b5cf6',
  cloud_sandbox: '#06b6d4',
  agent_sandbox: '#f59e0b',
};

function presenceColor(n: NodeView): string {
  if (n.banned) return '#f43f5e';
  switch (n.presence) {
    case 'online':
      return '#10b981';
    case 'suspended':
      return '#f59e0b';
    case 'waking':
      return '#06b6d4';
    default:
      return '#64748b';
  }
}

function escapeHtml(raw: string): string {
  return raw.replace(/[&<>"']/g, (ch) => (
    { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[ch] ?? ch
  ));
}

function buildNodeCardHTML(node: NodeView, wsOnline: boolean, darkMode: boolean): string {
  const accent = node.banned ? '#f43f5e' : (KIND_ACCENT[node.kind] ?? '#64748b');
  const dot = presenceColor(node);
  const bg = darkMode ? '#0f172a' : '#ffffff';
  const border = darkMode ? '#1e293b' : '#e2e8f0';
  const fg = darkMode ? '#f1f5f9' : '#0f172a';
  const muted = darkMode ? '#94a3b8' : '#64748b';
  const caps = (node.capabilities ?? []).slice(0, 3);

  const capPills = caps
    .map(
      (c) =>
        `<span style="display:inline-block;padding:1px 6px;border-radius:999px;font-size:10px;font-family:ui-monospace,monospace;background:${darkMode ? 'rgba(6,182,212,0.14)' : 'rgba(6,182,212,0.1)'};color:${darkMode ? '#67e8f9' : '#0e7490'};border:1px solid rgba(6,182,212,0.3);">${escapeHtml(c)}</span>`,
    )
    .join('');

  const wsBadge = wsOnline
    ? `<span style="padding:1px 5px;border-radius:999px;font-size:9px;font-family:ui-monospace,monospace;background:rgba(16,185,129,0.15);color:#10b981;border:1px solid rgba(16,185,129,0.35);">WS</span>`
    : '';

  const statusText = node.banned ? 'banned' : node.presence;
  const subLabel = node.externalId ? `ext: ${node.externalId}` : node.deviceNetId;

  return `
    <div style="width:228px;height:108px;box-sizing:border-box;border-radius:10px;background:${bg};border:1px solid ${border};border-left:4px solid ${accent};padding:10px 12px;display:flex;flex-direction:column;justify-content:space-between;font-family:-apple-system,BlinkMacSystemFont,Segoe UI,sans-serif;box-shadow:0 4px 16px rgba(0,0,0,${darkMode ? '0.35' : '0.08'});cursor:pointer;">
      <div style="display:flex;align-items:center;justify-content:space-between;gap:6px;">
        <div style="display:flex;align-items:center;gap:6px;min-width:0;">
          <span style="width:8px;height:8px;border-radius:50%;background:${dot};flex-shrink:0;"></span>
          <span style="font-family:ui-monospace,monospace;font-size:12px;font-weight:700;color:${fg};overflow:hidden;text-overflow:ellipsis;white-space:nowrap;">${escapeHtml(node.nodeId)}</span>
        </div>
        ${wsBadge}
      </div>
      <div style="display:flex;align-items:center;justify-content:space-between;gap:6px;">
        <span style="font-size:10px;font-family:ui-monospace,monospace;padding:1px 6px;border-radius:4px;background:${accent}22;color:${accent};font-weight:600;">${escapeHtml(node.kind)}</span>
        <span style="font-size:10px;font-family:ui-monospace,monospace;color:${dot};">${escapeHtml(statusText)}</span>
      </div>
      <div style="font-size:10px;font-family:ui-monospace,monospace;color:${muted};overflow:hidden;text-overflow:ellipsis;white-space:nowrap;">
        ${escapeHtml(subLabel || '—')}
      </div>
      <div style="display:flex;gap:4px;flex-wrap:nowrap;overflow:hidden;">
        ${capPills || `<span style="font-size:10px;color:${muted};">no capabilities advertised</span>`}
      </div>
    </div>
  `;
}

export const TopologyPage: React.FC<TopologyPageProps> = ({ topology, darkMode }) => {
  const containerRef = useRef<HTMLDivElement | null>(null);
  const graphRef = useRef<Graph | null>(null);
  const [selected, setSelected] = useState<NodeView | null>(null);

  const nodeMap = useMemo(() => {
    const m = new Map<string, NodeView>();
    for (const n of topology.nodes ?? []) {
      m.set(n.nodeId, n);
    }
    return m;
  }, [topology.nodes]);

  useEffect(() => {
    const el = containerRef.current;
    if (!el) return;

    const graph = new Graph({
      container: el,
      autoResize: true,
      panning: { enabled: true },
      mousewheel: { enabled: true, modifiers: ['ctrl', 'meta'], minScale: 0.4, maxScale: 2 },
      background: { color: darkMode ? '#070b14' : '#f8fafc' },
      grid: {
        visible: true,
        type: 'dot',
        size: 18,
        args: { color: darkMode ? '#1e293b' : '#cbd5e1', thickness: 1 },
      },
      interacting: { nodeMovable: true, edgeMovable: false },
    });

    graphRef.current = graph;

    const nodes = topology.nodes ?? [];
    const edges = topology.edges ?? [];
    const wsSet = new Set(topology.connectedNodes ?? []);

    // Group nodes cleanly into an organic ring/grid layout.
    const count = nodes.length;
    const cx = 420;
    const cy = 240;
    const rx = Math.max(250, count * 46);
    const ry = Math.max(165, count * 28);

    nodes.forEach((n, idx) => {
      const angle = (2 * Math.PI * idx) / Math.max(count, 1) - Math.PI / 2;
      const x = count === 1 ? cx - 114 : cx + rx * Math.cos(angle) - 114;
      const y = count === 1 ? cy - 54 : cy + ry * Math.sin(angle) - 54;
      const html = buildNodeCardHTML(n, wsSet.has(n.nodeId), darkMode);

      graph.addNode({
        id: n.nodeId,
        shape: 'html',
        x,
        y,
        width: 228,
        height: 108,
        html: () => {
          const wrap = document.createElement('div');
          wrap.innerHTML = html;
          return wrap.firstElementChild as HTMLElement;
        },
      });
    });

    edges.forEach((e, idx) => {
      if (!graph.getCellById(e.fromNodeId) || !graph.getCellById(e.toNodeId)) return;
      graph.addEdge({
        id: `edge-${idx}-${e.fromNodeId}-${e.toNodeId}`,
        source: e.fromNodeId,
        target: e.toNodeId,
        connector: { name: 'smooth' },
        attrs: {
          line: {
            stroke: '#06b6d4',
            strokeWidth: 2,
            strokeDasharray: '6 4',
            style: { animation: 'x6-edge-dash 28s linear infinite' },
            targetMarker: { name: 'block', width: 9, height: 6, fill: '#06b6d4' },
          },
        },
        labels: [
          {
            attrs: {
              label: {
                text: `${e.kind} (${e.count})`,
                fill: darkMode ? '#67e8f9' : '#0e7490',
                fontSize: 11,
                fontFamily: 'ui-monospace, monospace',
              },
              body: {
                fill: darkMode ? '#0f172a' : '#ffffff',
                stroke: '#06b6d4',
                strokeWidth: 1,
                rx: 4,
                ry: 4,
                refWidth: 10,
                refHeight: 6,
                refX: -5,
                refY: -3,
              },
            },
          },
        ],
      });
    });

    graph.on('node:click', ({ node }) => {
      const target = nodeMap.get(node.id);
      if (target) setSelected(target);
    });

    if (nodes.length > 0) {
      graph.zoomToFit({ padding: 48, maxScale: 1.05 });
    }

    return () => {
      graph.dispose();
      graphRef.current = null;
    };
  }, [topology, darkMode, nodeMap]);

  return (
    <div className="space-y-4">
      <Card>
        <CardHeader className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
          <div>
            <CardTitle>Live DeviceNet Interconnect Topology (@antv/x6)</CardTitle>
            <CardDescription>
              Drag nodes to rearrange, scroll to zoom, or click any card to inspect dual-anchor metadata.
            </CardDescription>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <Badge variant="blue">desktop</Badge>
            <Badge variant="purple">byo_server</Badge>
            <Badge variant="info">cloud_sandbox</Badge>
            <Badge variant="warning">agent_sandbox</Badge>
            <div className="ml-2 flex items-center gap-1">
              <Button variant="outline" size="icon" onClick={() => graphRef.current?.zoom(0.15)} title="Zoom in">
                <ZoomIn className="h-3.5 w-3.5" />
              </Button>
              <Button variant="outline" size="icon" onClick={() => graphRef.current?.zoom(-0.15)} title="Zoom out">
                <ZoomOut className="h-3.5 w-3.5" />
              </Button>
              <Button
                variant="outline"
                size="icon"
                onClick={() => graphRef.current?.zoomToFit({ padding: 48, maxScale: 1.05 })}
                title="Fit to view"
              >
                <Maximize2 className="h-3.5 w-3.5" />
              </Button>
            </div>
          </div>
        </CardHeader>
        <CardContent>
          {(topology.nodes?.length ?? 0) === 0 ? (
            <div className="flex h-[480px] items-center justify-center rounded-md border border-dashed border-border text-xs text-muted-foreground">
              No nodes in topology yet. Connect with a Bearer token or register devices to visualize live edges.
            </div>
          ) : (
            <div
              ref={containerRef}
              className="h-[520px] w-full overflow-hidden rounded-md border border-border"
            />
          )}
        </CardContent>
      </Card>

      <ConsoleDialog
        open={selected !== null}
        onOpenChange={(open) => {
          if (!open) setSelected(null);
        }}
        side="right"
        title={selected ? `Node Inspector · ${selected.nodeId}` : 'Node Inspector'}
        description={selected ? `${selected.owner.tenantId}/${selected.owner.userId} · ${selected.kind}` : undefined}
      >
        {selected && (
          <div className="space-y-4">
            <div className="grid grid-cols-2 gap-2.5 text-xs">
              <div className="rounded-md border border-border bg-secondary/30 p-2.5">
                <div className="text-[10px] uppercase tracking-wider text-muted-foreground">External ID</div>
                <div className="mt-1 flex items-center justify-between gap-2 font-mono">
                  <span className="truncate">{selected.externalId || '—'}</span>
                  {selected.externalId && <CopyButton text={selected.externalId} />}
                </div>
              </div>
              <div className="rounded-md border border-border bg-secondary/30 p-2.5">
                <div className="text-[10px] uppercase tracking-wider text-muted-foreground">Presence</div>
                <div className="mt-1">
                  <Badge variant={selected.banned ? 'destructive' : selected.presence === 'online' ? 'success' : 'warning'}>
                    {selected.banned ? 'banned' : selected.presence}
                  </Badge>
                </div>
              </div>
              <div className="col-span-2 rounded-md border border-border bg-secondary/30 p-2.5">
                <div className="text-[10px] uppercase tracking-wider text-muted-foreground">Cryptographic DeviceNet ID</div>
                <div className="mt-1 flex items-center justify-between gap-2 font-mono text-[11px]">
                  <span className="truncate">{selected.deviceNetId || '—'}</span>
                  {selected.deviceNetId && <CopyButton text={selected.deviceNetId} />}
                </div>
              </div>
            </div>

            <div className="space-y-1.5">
              <div className="text-[11px] font-medium text-muted-foreground">Capabilities</div>
              <div className="flex flex-wrap gap-1.5">
                {(selected.capabilities ?? []).length > 0
                  ? selected.capabilities!.map((c) => <Badge key={c} variant="info">{c}</Badge>)
                  : <span className="text-xs text-muted-foreground">None advertised</span>}
              </div>
            </div>

            <div className="space-y-1.5">
              <div className="text-[11px] font-medium text-muted-foreground">Labels</div>
              <div className="flex flex-wrap gap-1.5">
                {selected.labels && Object.keys(selected.labels).length > 0
                  ? Object.entries(selected.labels).map(([k, v]) => <Badge key={k}>{k}={v}</Badge>)
                  : <span className="text-xs text-muted-foreground">No labels</span>}
              </div>
            </div>

            <div className="space-y-1.5">
              <div className="flex items-center justify-between">
                <span className="text-[11px] font-medium text-muted-foreground">Raw NodeView Payload</span>
                <CopyButton text={JSON.stringify(selected, null, 2)} label="Copy JSON" />
              </div>
              <pre className="overflow-x-auto rounded-md border border-border bg-background p-3 font-mono text-[11px] leading-relaxed">
                {JSON.stringify(selected, null, 2)}
              </pre>
            </div>
          </div>
        )}
      </ConsoleDialog>
    </div>
  );
};
