import { useCallback, useEffect, useState } from 'react';
import { Badge, Box, Button, Code, Group, Loader, Stack, Table, Text, Title } from '@mantine/core';
import { notifications } from '@mantine/notifications';
import { RefreshCw } from 'lucide-react';
import { useTranslation } from 'react-i18next';
import { api } from '../api';
import type { HostView } from '../types';
import { formatBytesMiB, formatRelativeTime, getErrorMessage } from '../utils/format';

export function HostsPage() {
  const { t } = useTranslation();
  const [loading, setLoading] = useState(true);
  const [hosts, setHosts] = useState<HostView[]>([]);

  const loadHosts = useCallback(async () => {
    setLoading(true);
    try {
      const list = await api.listHosts();
      setHosts(list);
    } catch (err) {
      notifications.show({
        title: t('hosts.toastLoadFailed'),
        message: getErrorMessage(err),
        color: 'red',
      });
    } finally {
      setLoading(false);
    }
  }, [t]);

  useEffect(() => {
    void loadHosts();
  }, [loadHosts]);

  return (
    <Stack gap="md">
      <Group justify="space-between" align="center">
        <Title order={3} c="#0f172a">
          {t('hosts.title')}
        </Title>
        <Button
          variant="default"
          leftSection={<RefreshCw size={13} />}
          loading={loading}
          onClick={() => void loadHosts()}
        >
          {t('common.refresh')}
        </Button>
      </Group>

      <Text size="xs" c="#64748b">
        {t('hosts.count', { count: hosts.length })}
      </Text>

      <Box className="console-table-wrap">
        {loading && hosts.length === 0 ? (
          <Group justify="center" py="xl">
            <Loader size="sm" />
          </Group>
        ) : hosts.length === 0 ? (
          <Box py="xl" px="md" ta="center">
            <Text size="sm" c="#64748b">
              {t('hosts.empty')}
            </Text>
          </Box>
        ) : (
          <Table>
            <Table.Thead>
              <Table.Tr>
                <Table.Th>{t('hosts.colHostId')}</Table.Th>
                <Table.Th>{t('hosts.colProvider')}</Table.Th>
                <Table.Th>{t('hosts.colSlots')}</Table.Th>
                <Table.Th>{t('hosts.colIsolation')}</Table.Th>
                <Table.Th>{t('hosts.colMemory')}</Table.Th>
                <Table.Th>{t('hosts.colStatus')}</Table.Th>
                <Table.Th>{t('hosts.colHeartbeat')}</Table.Th>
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
                      {t('hosts.slotsSummary', {
                        used: host.capacity.slotsUsed,
                        total: host.capacity.slotsTotal,
                      })}
                      {host.capacity.slotsWarm > 0
                        ? t('hosts.slotsWarmSuffix', { warm: host.capacity.slotsWarm })
                        : ''}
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
                      {host.draining ? t('hosts.statusDraining') : t('hosts.statusReady')}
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
