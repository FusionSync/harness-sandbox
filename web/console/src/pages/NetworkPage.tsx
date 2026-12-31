import { useCallback, useEffect, useMemo, useState } from 'react';
import {
  ActionIcon,
  Alert,
  Badge,
  Box,
  Button,
  Code,
  Divider,
  Group,
  Loader,
  Modal,
  NumberInput,
  PasswordInput,
  SegmentedControl,
  Select,
  Stack,
  Switch,
  Table,
  Tabs,
  Text,
  TextInput,
  Title,
  Tooltip,
} from '@mantine/core';
import { modals } from '@mantine/modals';
import { notifications } from '@mantine/notifications';
import { AlertCircle, ArrowRight, Pencil, Plus, RefreshCw, Trash2 } from 'lucide-react';
import { api } from '../api';
import { TopologyGraph } from '../components/TopologyGraph';
import type {
  ConnectionRecordView,
  NodeView,
  RelayAuthConfig,
  RelayKind,
  RelayView,
} from '../types';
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

export function NetworkPage() {
  const [activeTab, setActiveTab] = useState<string>('connections');
  const [connStatus, setConnStatus] = useState<string>('all');
  const [loading, setLoading] = useState(true);

  const [connections, setConnections] = useState<ConnectionRecordView[]>([]);
  const [activeConnections, setActiveConnections] = useState<ConnectionRecordView[]>([]);
  const [relays, setRelays] = useState<RelayView[]>([]);
  const [nodes, setNodes] = useState<NodeView[]>([]);

  // Relay modal state
  const [relayModalOpen, setRelayModalOpen] = useState(false);
  const [editingRelay, setEditingRelay] = useState<RelayView | null>(null);
  const [relayName, setRelayName] = useState('');
  const [relayKind, setRelayKind] = useState<RelayKind>('turn');
  const [relayEndpoint, setRelayEndpoint] = useState('');
  const [relayRegion, setRelayRegion] = useState('default');
  const [relayWeight, setRelayWeight] = useState<number>(100);
  const [relayEnabled, setRelayEnabled] = useState<boolean>(true);
  const [sharedSecret, setSharedSecret] = useState('');
  const [authUsername, setAuthUsername] = useState('');
  const [authCredential, setAuthCredential] = useState('');
  const [savingRelay, setSavingRelay] = useState(false);
  const [relayError, setRelayError] = useState<string | null>(null);

  const loadData = useCallback(async () => {
    setLoading(true);
    try {
      const [connRes, activeConnRes, relaysRes, nodesRes] = await Promise.all([
        api.listConnections({
          status: connStatus === 'all' ? undefined : connStatus,
          limit: 200,
        }),
        api.listConnections({ status: 'active', limit: 200 }),
        api.listRelays(),
        api.listNodes(),
      ]);
      setConnections(connRes.connections);
      setActiveConnections(activeConnRes.connections);
      setRelays(relaysRes);
      setNodes(nodesRes);
    } catch (err) {
      notifications.show({
        title: 'Failed to load network data',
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

  const openCreateRelay = () => {
    setEditingRelay(null);
    setRelayName('');
    setRelayKind('turn');
    setRelayEndpoint('');
    setRelayRegion('default');
    setRelayWeight(100);
    setRelayEnabled(true);
    setSharedSecret('');
    setAuthUsername('');
    setAuthCredential('');
    setRelayError(null);
    setRelayModalOpen(true);
  };

  const openEditRelay = (relay: RelayView) => {
    setEditingRelay(relay);
    setRelayName(relay.name);
    setRelayKind(relay.kind);
    setRelayEndpoint(relay.endpoint);
    setRelayRegion(relay.region);
    setRelayWeight(relay.weight);
    setRelayEnabled(relay.enabled);
    setSharedSecret('');
    setAuthUsername('');
    setAuthCredential('');
    setRelayError(null);
    setRelayModalOpen(true);
  };

  const handleSaveRelay = async (e: React.FormEvent) => {
    e.preventDefault();
    setRelayError(null);
    if (!relayName.trim() || !relayEndpoint.trim()) {
      setRelayError('Name and endpoint are required.');
      return;
    }

    let authConfig: RelayAuthConfig | undefined;
    if (sharedSecret.trim() || authUsername.trim() || authCredential.trim()) {
      authConfig = {
        sharedSecret: sharedSecret.trim() || undefined,
        username: authUsername.trim() || undefined,
        credential: authCredential.trim() || undefined,
      };
    }

    setSavingRelay(true);
    try {
      if (editingRelay) {
        await api.updateRelay(editingRelay.id, {
          name: relayName.trim(),
          kind: relayKind,
          endpoint: relayEndpoint.trim(),
          region: relayRegion.trim() || 'default',
          weight: relayWeight,
          enabled: relayEnabled,
          ...(authConfig ? { authConfig } : {}),
        });
        notifications.show({
          title: 'Relay updated',
          message: `Updated ${relayName.trim()}.`,
          color: 'teal',
        });
      } else {
        await api.createRelay({
          name: relayName.trim(),
          kind: relayKind,
          endpoint: relayEndpoint.trim(),
          region: relayRegion.trim() || 'default',
          weight: relayWeight,
          enabled: relayEnabled,
          authConfig,
        });
        notifications.show({
          title: 'Relay created',
          message: `Added ${relayName.trim()}.`,
          color: 'teal',
        });
      }
      setRelayModalOpen(false);
      await loadData();
    } catch (err) {
      setRelayError(getErrorMessage(err));
    } finally {
      setSavingRelay(false);
    }
  };

  const handleToggleRelay = async (relay: RelayView, nextEnabled: boolean) => {
    try {
      const updated = await api.updateRelay(relay.id, { enabled: nextEnabled });
      setRelays((prev) => prev.map((r) => (r.id === updated.id ? updated : r)));
    } catch (err) {
      notifications.show({
        title: 'Update failed',
        message: getErrorMessage(err),
        color: 'red',
      });
    }
  };

  const confirmDeleteRelay = (relay: RelayView) => {
    modals.openConfirmModal({
      title: 'Delete Relay Endpoint',
      children: (
        <Text size="sm" c="#334155">
          Delete relay <Code>{relay.name}</Code> (<Code>{relay.endpoint}</Code>)?
        </Text>
      ),
      labels: { confirm: 'Delete', cancel: 'Cancel' },
      confirmProps: { color: 'red' },
      onConfirm: async () => {
        try {
          await api.deleteRelay(relay.id);
          notifications.show({
            title: 'Relay deleted',
            message: `Removed ${relay.name}.`,
            color: 'teal',
          });
          await loadData();
        } catch (err) {
          notifications.show({
            title: 'Delete failed',
            message: getErrorMessage(err),
            color: 'red',
          });
        }
      },
    });
  };

  return (
    <Stack gap="md">
      <Group justify="space-between" align="center">
        <Title order={3} c="#0f172a">
          Network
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

      <Tabs value={activeTab} onChange={(v) => v && setActiveTab(v)}>
        <Tabs.List mb="md">
          <Tabs.Tab value="connections">Connections</Tabs.Tab>
          <Tabs.Tab value="topology">Topology</Tabs.Tab>
          <Tabs.Tab value="relays">Relays</Tabs.Tab>
        </Tabs.List>

        <Tabs.Panel value="connections">
          <Stack gap="sm">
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
                          <Badge
                            size="xs"
                            variant="light"
                            color={pathBadgeColor(conn.pathKind)}
                          >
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
                          <Badge
                            size="xs"
                            variant="light"
                            color={connStatusColor(conn.status)}
                          >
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
        </Tabs.Panel>

        <Tabs.Panel value="topology">
          <TopologyGraph
            nodes={nodes}
            relays={relays}
            activeConnections={activeConnections}
            loading={loading}
            onRefresh={() => void loadData()}
          />
        </Tabs.Panel>

        <Tabs.Panel value="relays">
          <Stack gap="sm">
            <Group justify="space-between" align="center">
              <Text size="xs" c="#64748b">
                {relays.length} configured {relays.length === 1 ? 'endpoint' : 'endpoints'}
              </Text>
              <Button leftSection={<Plus size={13} />} onClick={openCreateRelay}>
                Add Relay
              </Button>
            </Group>

            <Box className="console-table-wrap">
              {loading && relays.length === 0 ? (
                <Group justify="center" py="xl">
                  <Loader size="sm" />
                </Group>
              ) : relays.length === 0 ? (
                <Box py="xl" px="md" ta="center">
                  <Text size="sm" c="#64748b">
                    No STUN, TURN, or circuit-relay endpoints configured.
                  </Text>
                </Box>
              ) : (
                <Table>
                  <Table.Thead>
                    <Table.Tr>
                      <Table.Th>Name</Table.Th>
                      <Table.Th>Kind</Table.Th>
                      <Table.Th>Endpoint</Table.Th>
                      <Table.Th>Region</Table.Th>
                      <Table.Th>Weight</Table.Th>
                      <Table.Th>Auth</Table.Th>
                      <Table.Th>Enabled</Table.Th>
                      <Table.Th w={88}>Actions</Table.Th>
                    </Table.Tr>
                  </Table.Thead>
                  <Table.Tbody>
                    {relays.map((relay) => (
                      <Table.Tr key={relay.id}>
                        <Table.Td fw={500}>{relay.name}</Table.Td>
                        <Table.Td>
                          <Badge size="xs" variant="light" color={pathBadgeColor(relay.kind)}>
                            {relay.kind}
                          </Badge>
                        </Table.Td>
                        <Table.Td>
                          <Code fz="xs">{relay.endpoint}</Code>
                        </Table.Td>
                        <Table.Td>
                          <Text size="xs" c="#334155">
                            {relay.region}
                          </Text>
                        </Table.Td>
                        <Table.Td>
                          <Text size="xs" c="#334155">
                            {relay.weight}
                          </Text>
                        </Table.Td>
                        <Table.Td>
                          <Badge
                            size="xs"
                            variant="outline"
                            color={relay.hasAuthConfig ? 'teal' : 'gray'}
                          >
                            {relay.hasAuthConfig ? 'Encrypted' : 'None'}
                          </Badge>
                        </Table.Td>
                        <Table.Td>
                          <Switch
                            size="xs"
                            checked={relay.enabled}
                            onChange={(e) => void handleToggleRelay(relay, e.currentTarget.checked)}
                          />
                        </Table.Td>
                        <Table.Td>
                          <Group gap={4} wrap="nowrap">
                            <Tooltip label="Edit relay">
                              <ActionIcon
                                variant="subtle"
                                color="gray"
                                size="sm"
                                onClick={() => openEditRelay(relay)}
                              >
                                <Pencil size={13} />
                              </ActionIcon>
                            </Tooltip>
                            <Tooltip label="Delete relay">
                              <ActionIcon
                                variant="subtle"
                                color="red"
                                size="sm"
                                onClick={() => confirmDeleteRelay(relay)}
                              >
                                <Trash2 size={13} />
                              </ActionIcon>
                            </Tooltip>
                          </Group>
                        </Table.Td>
                      </Table.Tr>
                    ))}
                  </Table.Tbody>
                </Table>
              )}
            </Box>
          </Stack>
        </Tabs.Panel>
      </Tabs>

      <Modal
        opened={relayModalOpen}
        onClose={() => setRelayModalOpen(false)}
        title={editingRelay ? `Edit Relay — ${editingRelay.name}` : 'Add Relay Endpoint'}
        size="md"
      >
        <form onSubmit={handleSaveRelay}>
          <Stack gap="sm">
            {relayError && (
              <Alert color="red" variant="light" icon={<AlertCircle size={16} />}>
                {relayError}
              </Alert>
            )}

            <Group grow>
              <TextInput
                label="Name"
                placeholder="Primary TURN"
                required
                value={relayName}
                onChange={(e) => setRelayName(e.currentTarget.value)}
              />
              <Select
                label="Kind"
                value={relayKind}
                onChange={(v) => v && setRelayKind(v as RelayKind)}
                data={[
                  { value: 'stun', label: 'STUN' },
                  { value: 'turn', label: 'TURN' },
                  { value: 'relay', label: 'Circuit Relay' },
                ]}
              />
            </Group>

            <TextInput
              label="Endpoint"
              placeholder="turn:turn.example.com:3478?transport=udp"
              required
              value={relayEndpoint}
              onChange={(e) => setRelayEndpoint(e.currentTarget.value)}
            />

            <Group grow align="flex-end">
              <TextInput
                label="Region"
                placeholder="us-west"
                value={relayRegion}
                onChange={(e) => setRelayRegion(e.currentTarget.value)}
              />
              <NumberInput
                label="Weight"
                min={0}
                value={relayWeight}
                onChange={(v) => setRelayWeight(typeof v === 'number' ? v : 100)}
              />
            </Group>

            <Switch
              label="Enabled"
              checked={relayEnabled}
              onChange={(e) => setRelayEnabled(e.currentTarget.checked)}
            />

            <Divider
              label={
                editingRelay?.hasAuthConfig
                  ? 'Replace Encrypted Auth Secret (leave blank to keep existing)'
                  : 'Optional Auth Secret (encrypted at rest)'
              }
              labelPosition="left"
              color="#e2e8f0"
            />

            <PasswordInput
              label="Shared Secret (coturn use-auth-secret)"
              placeholder="Optional HMAC shared secret"
              value={sharedSecret}
              onChange={(e) => setSharedSecret(e.currentTarget.value)}
            />
            <Group grow>
              <TextInput
                label="Static Username"
                placeholder="Optional"
                value={authUsername}
                onChange={(e) => setAuthUsername(e.currentTarget.value)}
              />
              <PasswordInput
                label="Static Credential"
                placeholder="Optional"
                value={authCredential}
                onChange={(e) => setAuthCredential(e.currentTarget.value)}
              />
            </Group>

            <Group justify="flex-end" mt="xs">
              <Button variant="default" onClick={() => setRelayModalOpen(false)}>
                Cancel
              </Button>
              <Button type="submit" loading={savingRelay}>
                {editingRelay ? 'Save Changes' : 'Create Relay'}
              </Button>
            </Group>
          </Stack>
        </form>
      </Modal>
    </Stack>
  );
}
