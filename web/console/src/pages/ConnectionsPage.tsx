import { useCallback, useEffect, useMemo, useState } from 'react';
import {
  Badge,
  Box,
  Button,
  Code,
  Group,
  Loader,
  SegmentedControl,
  Stack,
  Table,
  Text,
  Title,
} from '@mantine/core';
import { notifications } from '@mantine/notifications';
import { ArrowRight, RefreshCw } from 'lucide-react';
import { api } from '../api';
import type { ConnectionRecordView, NodeView } from '../types';
import { formatDateTime, getErrorMessage, shortId } from '../utils/format';

function pathBadgeColor(kind: string): string {
  switch (kind) {
    case 'p2p':
      return 'teal';
    case 'turn':
      return 'blue';
    default:
      return 'gray';
  }
}

function connStatusColor(status: string): string {
  switch (status) {
    case 'active':
      return 'teal';
    case 'rejected':
      return 'red';
    default:
      return 'gray';
  }
}

export function ConnectionsPage() {
  const [connStatus, setConnStatus] = useState<string>('all');
  const [loading, setLoading] = useState(true);
  const [connections, setConnections] = useState<ConnectionRecordView[]>([]);
  const [nodes, setNodes] = useState<NodeView[]>([]);

  const loadData = useCallback(async () => {
    setLoading(true);
    try {
      const [connRes, nodesRes] = await Promise.all([
        api.listConnections({
          status: connStatus === 'all' ? undefined : connStatus,
          limit: 200,
        }),
        api.listNodes(),
      ]);
      setConnections(connRes.connections);
      setNodes(nodesRes);
    } catch (err) {
      notifications.show({
        title: 'Failed to load connections',
        message: getErrorMessage(err),
        color: 'red',
      });
    } finally {
      setLoading(false);
    }
  }, [connStatus]);

  useEffect(() => {
    void loadData();
  }, [loadData]);

  const nodeLabel = useMemo(() => {
    const map = new Map<string, string>();
    for (const n of nodes) {
      map.set(n.id, n.displayName || shortId(n.id));
    }
    return (id: string) => map.get(id) || shortId(id);
  }, [nodes]);

  return (
    <Stack gap="md">
      <Group justify="space-between" align="center">
        <Title order={3} c="#0f172a">
          Connections
        </Title>
        <Button
          variant="default"
          leftSection={<RefreshCw size={13} />}
          loading={loading}
          onClick={() => void loadData()}
        >
          Refresh
        </Button>
      </Group>

      <Group justify="space-between" align="center">
        <SegmentedControl
          size="xs"
          value={connStatus}
          onChange={setConnStatus}
          data={[
            { label: 'All', value: 'all' },
            { label: 'Active', value: 'active' },
            { label: 'Closed', value: 'closed' },
          ]}
        />
        <Text size="xs" c="#64748b">
          {connections.length} {connections.length === 1 ? 'record' : 'records'}
        </Text>
      </Group>

      <Box className="console-table-wrap">
        {loading && connections.length === 0 ? (
          <Group justify="center" py="xl">
            <Loader size="sm" />
          </Group>
        ) : connections.length === 0 ? (
          <Box py="xl" px="md" ta="center">
            <Text size="sm" c="#64748b">
              No connection records match this filter.
            </Text>
          </Box>
        ) : (
          <Table>
            <Table.Thead>
              <Table.Tr>
                <Table.Th>Source → Target</Table.Th>
                <Table.Th>Capability</Table.Th>
                <Table.Th>Path</Table.Th>
                <Table.Th>Relay Endpoint</Table.Th>
                <Table.Th>RTT</Table.Th>
                <Table.Th>Status</Table.Th>
                <Table.Th>Started / Ended</Table.Th>
              </Table.Tr>
            </Table.Thead>
            <Table.Tbody>
              {connections.map((conn) => (
                <Table.Tr key={`${conn.id}-${conn.startedAt}`}>
                  <Table.Td>
                    <Group gap={6} wrap="nowrap">
                      <Text size="xs" fw={500} c="#0f172a">
                        {nodeLabel(conn.srcNodeId)}
                      </Text>
                      <ArrowRight size={12} color="#94a3b8" />
                      <Text size="xs" fw={500} c="#0f172a">
                        {nodeLabel(conn.dstNodeId)}
                      </Text>
                    </Group>
                  </Table.Td>
                  <Table.Td>
                    {conn.capability ? (
                      <Badge size="xs" variant="outline" color="gray">
                        {conn.capability}
                      </Badge>
                    ) : (
                      <Text size="xs" c="#94a3b8">
                        -
                      </Text>
                    )}
                  </Table.Td>
                  <Table.Td>
                    <Badge size="xs" variant="light" color={pathBadgeColor(conn.pathKind)}>
                      {conn.pathKind}
                    </Badge>
                  </Table.Td>
                  <Table.Td>
                    {conn.relayEndpoint ? (
                      <Code fz="xs">{conn.relayEndpoint}</Code>
                    ) : (
                      <Text size="xs" c="#94a3b8">
                        -
                      </Text>
                    )}
                  </Table.Td>
                  <Table.Td>
                    <Text size="xs" c="#334155">
                      {typeof conn.rttMs === 'number' ? `${conn.rttMs} ms` : '-'}
                    </Text>
                  </Table.Td>
                  <Table.Td>
                    <Badge size="xs" variant="light" color={connStatusColor(conn.status)}>
                      {conn.status}
                    </Badge>
                  </Table.Td>
                  <Table.Td>
                    <Text size="xs" c="#334155">
                      {formatDateTime(conn.startedAt)}
                    </Text>
                    {conn.endedAt && (
                      <Text size="11px" c="#64748b">
                        Ended {formatDateTime(conn.endedAt)}
                        {conn.closeReason ? ` (${conn.closeReason})` : ''}
                      </Text>
                    )}
                  </Table.Td>
                </Table.Tr>
              ))}
            </Table.Tbody>
          </Table>
        )}
      </Box>
    </Stack>
  );
}
