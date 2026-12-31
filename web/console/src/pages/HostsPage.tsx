import { useCallback, useEffect, useState } from 'react';
import { Badge, Box, Button, Code, Group, Loader, Stack, Table, Text, Title } from '@mantine/core';
import { notifications } from '@mantine/notifications';
import { RefreshCw } from 'lucide-react';
import { api } from '../api';
import type { HostView } from '../types';
import { formatBytesMiB, formatRelativeTime, getErrorMessage } from '../utils/format';

export function HostsPage() {
  const [loading, setLoading] = useState(true);
  const [hosts, setHosts] = useState<HostView[]>([]);

  const loadHosts = useCallback(async () => {
    setLoading(true);
    try {
      const list = await api.listHosts();
      setHosts(list);
    } catch (err) {
      notifications.show({
        title: 'Failed to load hosts',
        message: getErrorMessage(err),
        color: 'red',
      });
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void loadHosts();
  }, [loadHosts]);

  return (
    <Stack gap="md">
      <Group justify="space-between" align="center">
        <Title order={3} c="#0f172a">
          Hosts
        </Title>
        <Button
          variant="default"
          leftSection={<RefreshCw size={13} />}
          loading={loading}
          onClick={() => void loadHosts()}
        >
          Refresh
        </Button>
      </Group>

      <Text size="xs" c="#64748b">
        {hosts.length} connected supervisor {hosts.length === 1 ? 'host' : 'hosts'}
      </Text>

      <Box className="console-table-wrap">
        {loading && hosts.length === 0 ? (
          <Group justify="center" py="xl">
            <Loader size="sm" />
          </Group>
        ) : hosts.length === 0 ? (
          <Box py="xl" px="md" ta="center">
            <Text size="sm" c="#64748b">
              No container hosts registered yet.
            </Text>
          </Box>
        ) : (
          <Table>
            <Table.Thead>
              <Table.Tr>
                <Table.Th>Host ID</Table.Th>
                <Table.Th>Provider</Table.Th>
                <Table.Th>Active Slots / Capacity</Table.Th>
                <Table.Th>Isolation</Table.Th>
                <Table.Th>Memory</Table.Th>
                <Table.Th>Status</Table.Th>
                <Table.Th>Last Heartbeat</Table.Th>
              </Table.Tr>
            </Table.Thead>
            <Table.Tbody>
              {hosts.map((host) => (
                <Table.Tr key={host.hostId}>
                  <Table.Td>
                    <Stack gap={2}>
                      <Code fz="xs">{host.hostId}</Code>
                      <Text size="11px" c="#64748b">
                        {host.baseUrl}
                      </Text>
                    </Stack>
                  </Table.Td>
                  <Table.Td>
                    <Badge size="xs" variant="outline" color="gray">
                      {host.provider}
                    </Badge>
                  </Table.Td>
                  <Table.Td>
                    <Text size="xs" c="#0f172a">
                      {host.capacity.slotsUsed} / {host.capacity.slotsTotal} slots
                      {host.capacity.slotsWarm > 0 ? ` (${host.capacity.slotsWarm} warm)` : ''}
                    </Text>
                  </Table.Td>
                  <Table.Td>
                    <Text size="xs" c="#475569">
                      {host.capacity.isolationLevel || '-'}
                    </Text>
                  </Table.Td>
                  <Table.Td>
                    <Text size="xs" c="#334155">
                      {host.memoryCapMib
                        ? `${host.memoryUsedMib ?? 0} / ${host.memoryCapMib} MiB`
                        : formatBytesMiB(host.capacity.memoryAvailableBytes)}
                    </Text>
                  </Table.Td>
                  <Table.Td>
                    <Badge size="xs" variant="light" color={host.draining ? 'yellow' : 'teal'}>
                      {host.draining ? 'draining' : 'ready'}
                    </Badge>
                  </Table.Td>
                  <Table.Td>
                    <Text size="xs" c="#475569">
                      {formatRelativeTime(host.lastHeartbeat)}
                    </Text>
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
