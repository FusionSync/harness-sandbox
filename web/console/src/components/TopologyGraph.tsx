import { useEffect, useRef } from 'react';
import { Graph } from '@antv/x6';
import { ActionIcon, Box, Group, Paper, Stack, Text, Tooltip } from '@mantine/core';
import { Maximize2, RefreshCw, ZoomIn, ZoomOut } from 'lucide-react';
import type { ConnectionRecordView, NodeView, RelayView } from '../types';
import { shortId } from '../utils/format';

interface TopologyGraphProps {
  nodes: NodeView[];
  relays: RelayView[];
  activeConnections: ConnectionRecordView[];
  loading: boolean;
  onRefresh: () => void;
}

export function TopologyGraph({
  nodes,
  relays,
  activeConnections,
  loading,
  onRefresh,
}: TopologyGraphProps) {
  const containerRef = useRef<HTMLDivElement | null>(null);
  const graphRef = useRef<Graph | null>(null);

  useEffect(() => {
    const container = containerRef.current;
    if (!container || activeConnections.length === 0) {
      if (graphRef.current) {
        graphRef.current.dispose();
        graphRef.current = null;
      }
      return;
    }

    const initialWidth = container.clientWidth || 960;
    const initialHeight = container.clientHeight || 580;

    const graph = new Graph({
      container,
      width: initialWidth,
      height: initialHeight,
      background: {
        color: '#fafbfc',
      },
      grid: {
        size: 20,
        visible: true,
        type: 'dot',
        args: {
          color: '#cbd5e1',
          thickness: 1,
        },
      },
      panning: true,
      mousewheel: {
        enabled: true,
        modifiers: ['ctrl', 'meta'],
      },
      interacting: {
        nodeMovable: true,
        edgeMovable: false,
      },
    });
    graphRef.current = graph;

    const nodeMap = new Map<string, NodeView>();
    for (const n of nodes) nodeMap.set(n.id, n);

    const relayByEndpoint = new Map<string, RelayView>();
    for (const r of relays) relayByEndpoint.set(r.endpoint, r);

    // Collect participating peer nodes and relays solely from real active connections.
    const peerIds = new Set<string>();
    const relayEndpoints = new Set<string>();
    for (const conn of activeConnections) {
      peerIds.add(conn.srcNodeId);
      peerIds.add(conn.dstNodeId);
      if (conn.pathKind !== 'p2p' && conn.relayEndpoint) {
        relayEndpoints.add(conn.relayEndpoint);
      }
    }

    const peerList = Array.from(peerIds);
    const relayList = Array.from(relayEndpoints);

    const width = initialWidth;
    const height = initialHeight;
    const cx = width / 2;
    const cy = height / 2;
    const radius = Math.max(160, Math.min(width, height) * 0.34);

    // Place relays neatly across the center row if present.
    relayList.forEach((ep, idx) => {
      const relayInfo = relayByEndpoint.get(ep);
      const offsetX = (idx - (relayList.length - 1) / 2) * 210;
      graph.addNode({
        id: `relay:${ep}`,
        x: cx + offsetX - 88,
        y: cy - 28,
        width: 176,
        height: 56,
        shape: 'rect',
        attrs: {
          body: {
            fill: '#f8fafc',
            stroke: '#94a3b8',
            strokeWidth: 1.2,
            rx: 6,
            ry: 6,
          },
          label: {
            text: `${relayInfo?.name || 'Relay'}\n${(relayInfo?.kind || 'relay').toUpperCase()} · ${relayInfo?.region || 'default'}`,
            fill: '#0f172a',
            fontSize: 11,
            fontWeight: 500,
            fontFamily:
              '-apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, sans-serif',
          },
        },
      });
    });

    // Place peer nodes in a clean circle around the center.
    peerList.forEach((nodeId, idx) => {
      const angle = (2 * Math.PI * idx) / Math.max(peerList.length, 1) - Math.PI / 2;
      const x = cx + radius * Math.cos(angle) - 95;
      const y = cy + radius * Math.sin(angle) - 30;
      const node = nodeMap.get(nodeId);
      const online = node?.presence === 'online';
      const title = node?.displayName || shortId(nodeId);
      const sub = node?.deviceNetId ? shortId(node.deviceNetId, 14) : shortId(nodeId);

      graph.addNode({
        id: `node:${nodeId}`,
        x,
        y,
        width: 190,
        height: 60,
        shape: 'rect',
        attrs: {
          body: {
            fill: '#ffffff',
            stroke: online ? '#10b981' : '#cbd5e1',
            strokeWidth: 1.5,
            rx: 6,
            ry: 6,
          },
          label: {
            text: `${title}\n${sub}`,
            fill: '#0f172a',
            fontSize: 12,
            fontWeight: 500,
            fontFamily:
              '-apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, sans-serif',
          },
        },
      });
    });

    // Draw clean, static straight/orthogonal edges with path kind + RTT labels.
    activeConnections.forEach((conn) => {
      const rttLabel = typeof conn.rttMs === 'number' ? `${conn.rttMs} ms` : '';
      const edgeLabel = [conn.pathKind.toUpperCase(), rttLabel].filter(Boolean).join(' · ');
      const strokeColor =
        conn.pathKind === 'p2p' ? '#0f766e' : conn.pathKind === 'turn' ? '#2563eb' : '#64748b';

      const baseEdgeStyle = {
        line: {
          stroke: strokeColor,
          strokeWidth: 1.5,
          targetMarker: {
            name: 'block',
            width: 7,
            height: 5,
          },
        },
      };

      const labelCfg = {
        attrs: {
          label: {
            text: edgeLabel,
            fill: '#334155',
            fontSize: 11,
            fontWeight: 500,
          },
          body: {
            fill: '#ffffff',
            stroke: '#e2e8f0',
            strokeWidth: 1,
            rx: 4,
            ry: 4,
            refWidth: 10,
            refHeight: 4,
            refX: -5,
            refY: -2,
          },
        },
      };

      if (conn.pathKind !== 'p2p' && conn.relayEndpoint && relayEndpoints.has(conn.relayEndpoint)) {
        graph.addEdge({
          source: `node:${conn.srcNodeId}`,
          target: `relay:${conn.relayEndpoint}`,
          router: { name: 'normal' },
          attrs: baseEdgeStyle,
          labels: [labelCfg],
        });
        graph.addEdge({
          source: `relay:${conn.relayEndpoint}`,
          target: `node:${conn.dstNodeId}`,
          router: { name: 'normal' },
          attrs: baseEdgeStyle,
        });
      } else {
        graph.addEdge({
          source: `node:${conn.srcNodeId}`,
          target: `node:${conn.dstNodeId}`,
          router: { name: 'normal' },
          attrs: baseEdgeStyle,
          labels: [labelCfg],
        });
      }
    });

    graph.zoomToFit({ padding: 48, maxScale: 1.0 });

    const observer = new ResizeObserver(() => {
      if (containerRef.current && graphRef.current) {
        graphRef.current.resize(
          containerRef.current.clientWidth,
          containerRef.current.clientHeight || 540,
        );
      }
    });
    observer.observe(container);

    return () => {
      observer.disconnect();
      graph.dispose();
      graphRef.current = null;
    };
  }, [nodes, relays, activeConnections]);

  const handleZoom = (delta: number) => {
    graphRef.current?.zoom(delta);
  };

  const handleFit = () => {
    graphRef.current?.zoomToFit({ padding: 48, maxScale: 1.0 });
  };

  return (
    <Stack gap="sm">
      <Group justify="space-between" align="center">
        <Text size="xs" c="#64748b">
          {activeConnections.length} active{' '}
          {activeConnections.length === 1 ? 'connection' : 'connections'} ·{' '}
          {relays.filter((r) => r.enabled).length} enabled relays
        </Text>
        <Group gap={6}>
          <Tooltip label="Zoom in">
            <ActionIcon
              variant="default"
              size="sm"
              disabled={activeConnections.length === 0}
              onClick={() => handleZoom(0.15)}
            >
              <ZoomIn size={14} />
            </ActionIcon>
          </Tooltip>
          <Tooltip label="Zoom out">
            <ActionIcon
              variant="default"
              size="sm"
              disabled={activeConnections.length === 0}
              onClick={() => handleZoom(-0.15)}
            >
              <ZoomOut size={14} />
            </ActionIcon>
          </Tooltip>
          <Tooltip label="Fit view">
            <ActionIcon
              variant="default"
              size="sm"
              disabled={activeConnections.length === 0}
              onClick={handleFit}
            >
              <Maximize2 size={14} />
            </ActionIcon>
          </Tooltip>
          <Tooltip label="Refresh topology">
            <ActionIcon variant="default" size="sm" loading={loading} onClick={onRefresh}>
              <RefreshCw size={14} />
            </ActionIcon>
          </Tooltip>
        </Group>
      </Group>

      {activeConnections.length === 0 ? (
        <Paper
          withBorder
          p="xl"
          radius="sm"
          bg="#fafbfc"
          style={{
            borderColor: '#e2e8f0',
            minHeight: 'calc(100vh - 156px)',
            display: 'flex',
            alignItems: 'center',
            justifyContent: 'center',
          }}
        >
          <Stack align="center" gap={6} maw={420} ta="center">
            <Text size="sm" fw={600} c="#0f172a">
              No active mesh connections
            </Text>
            <Text size="xs" c="#64748b">
              The topology canvas only renders live records from connection_records with status
              &quot;active&quot;. Edges will appear here once peers establish active sessions.
            </Text>
          </Stack>
        </Paper>
      ) : (
        <Box ref={containerRef} className="x6-canvas-container" />
      )}
    </Stack>
  );
}
