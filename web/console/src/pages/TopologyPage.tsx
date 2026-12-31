import { useCallback, useEffect, useState } from 'react';
import { Group, Stack, Title } from '@mantine/core';
import { notifications } from '@mantine/notifications';
import { useTranslation } from 'react-i18next';
import { api } from '../api';
import { TopologyGraph } from '../components/TopologyGraph';
import type { ConnectionRecordView, NodeView, RelayView } from '../types';
import { getErrorMessage } from '../utils/format';

export function TopologyPage() {
  const { t } = useTranslation();
  const [loading, setLoading] = useState(true);
  const [activeConnections, setActiveConnections] = useState<ConnectionRecordView[]>([]);
  const [relays, setRelays] = useState<RelayView[]>([]);
  const [nodes, setNodes] = useState<NodeView[]>([]);

  const loadData = useCallback(async () => {
    setLoading(true);
    try {
      const [activeConnRes, relaysRes, nodesRes] = await Promise.all([
        api.listConnections({ status: 'active', limit: 200 }),
        api.listRelays(),
        api.listNodes(),
      ]);
      setActiveConnections(activeConnRes.connections);
      setRelays(relaysRes);
      setNodes(nodesRes);
    } catch (err) {
      notifications.show({
        title: t('topology.toastLoadFailed'),
        message: getErrorMessage(err),
        color: 'red',
      });
    } finally {
      setLoading(false);
    }
  }, [t]);

  useEffect(() => {
    void loadData();
  }, [loadData]);

  return (
    <Stack gap="md">
      <Group justify="space-between" align="center">
        <Title order={3} c="#0f172a">
          {t('topology.title')}
        </Title>
      </Group>

      <TopologyGraph
        nodes={nodes}
        relays={relays}
        activeConnections={activeConnections}
        loading={loading}
        onRefresh={() => void loadData()}
      />
    </Stack>
  );
}
