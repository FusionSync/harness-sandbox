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
  Paper,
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
import {
  AlertCircle,
  Pause,
  Play,
  Plus,
  RefreshCw,
  Square,
  Trash2,
} from 'lucide-react';
import { api } from '../api';
import { useAuth } from '../auth';
import type {
  HostView,
  InstanceDesiredState,
  InstanceMount,
  InstanceProvider,
  InstanceView,
  UserView,
} from '../types';
import { formatBytesMiB, formatRelativeTime, getErrorMessage, shortId } from '../utils/format';

function phaseBadgeColor(phase: string): string {
  switch (phase) {
    case 'running':
      return 'teal';
    case 'suspended':
      return 'yellow';
    case 'stopped':
      return 'gray';
    case 'error':
      return 'red';
    default:
      return 'blue';
  }
}

export function InstancesPage() {
  const { user } = useAuth();
  const isAdmin = user?.platformRole === 'admin';

  const [activeTab, setActiveTab] = useState<string>('instances');
  const [loading, setLoading] = useState(true);
  const [instances, setInstances] = useState<InstanceView[]>([]);
  const [hosts, setHosts] = useState<HostView[]>([]);
  const [users, setUsers] = useState<UserView[]>([]);
  const [busyId, setBusyId] = useState<string | null>(null);

  // Create modal state
  const [createOpen, setCreateOpen] = useState(false);
  const [provider, setProvider] = useState<InstanceProvider>('sandbox_slot');
  const [desiredState, setDesiredState] = useState<InstanceDesiredState>('running');
  const [startNow, setStartNow] = useState<boolean>(false);
  const [cpuMilli, setCpuMilli] = useState<number>(1000);
  const [memoryMib, setMemoryMib] = useState<number>(1024);
  const [pids, setPids] = useState<number>(256);
  const [idleSuspendSeconds, setIdleSuspendSeconds] = useState<number>(1800);
  const [mounts, setMounts] = useState<InstanceMount[]>([]);
  const [creating, setCreating] = useState(false);
  const [createError, setCreateError] = useState<string | null>(null);

  const loadData = useCallback(async () => {
    setLoading(true);
    try {
      const [instRes, hostsRes, usersRes] = await Promise.all([
        api.listInstances(),
        isAdmin ? api.listHosts() : Promise.resolve([]),
        isAdmin ? api.listUsers() : Promise.resolve([]),
      ]);
      setInstances(instRes);
      setHosts(hostsRes);
      setUsers(usersRes);
    } catch (err) {
      notifications.show({
        title: 'Failed to load instances',
        message: getErrorMessage(err),
        color: 'red',
      });
    } finally {
      setLoading(false);
    }
  }, [isAdmin]);

  useEffect(() => {
    void loadData();
  }, [loadData]);

  const userMap = useMemo(() => {
    const map = new Map<string, UserView>();
    for (const u of users) map.set(u.id, u);
    return map;
  }, [users]);

  const formatOwner = (ownerId: string) => {
    if (user && ownerId === user.id) return user.displayName || user.username || 'You';
    const found = userMap.get(ownerId);
    if (found) return found.displayName || found.username || found.authSubject;
    return shortId(ownerId);
  };

  const openCreateModal = () => {
    setProvider('sandbox_slot');
    setDesiredState('running');
    setStartNow(false);
    setCpuMilli(1000);
    setMemoryMib(1024);
    setPids(256);
    setIdleSuspendSeconds(1800);
    setMounts([]);
    setCreateError(null);
    setCreateOpen(true);
  };

  const addMountRow = () => {
    setMounts((prev) => [
      ...prev,
      { name: `mount-${prev.length + 1}`, source: '', target: '', read_only: false },
    ]);
  };

  const updateMountRow = (idx: number, patch: Partial<InstanceMount>) => {
    setMounts((prev) => prev.map((m, i) => (i === idx ? { ...m, ...patch } : m)));
  };

  const removeMountRow = (idx: number) => {
    setMounts((prev) => prev.filter((_, i) => i !== idx));
  };

  const handleCreate = async (e: React.FormEvent) => {
    e.preventDefault();
    setCreateError(null);
    setCreating(true);
    try {
      const cleanedMounts = mounts
        .filter((m) => m.name.trim() || m.source.trim() || m.target.trim())
        .map((m) => ({
          name: m.name.trim() || 'mount',
          source: m.source.trim(),
          target: m.target.trim(),
          read_only: m.read_only,
        }));

      await api.createInstance({
        provider,
        desiredState,
        startNow,
        spec: {
          limits: {
            cpu_milli: cpuMilli,
            memory_mib: memoryMib,
            pids,
          },
          mounts: cleanedMounts,
          idle_suspend_seconds: idleSuspendSeconds,
        },
      });
      setCreateOpen(false);
      notifications.show({
        title: 'Instance created',
        message: `Provisioned ${provider} instance.`,
        color: 'teal',
      });
      await loadData();
    } catch (err) {
      setCreateError(getErrorMessage(err));
    } finally {
      setCreating(false);
    }
  };

  const runLifecycle = async (id: string, action: 'start' | 'suspend' | 'stop') => {
    setBusyId(id);
    try {
      const updated =
        action === 'start'
          ? await api.startInstance(id)
          : action === 'suspend'
            ? await api.suspendInstance(id)
            : await api.stopInstance(id);
      setInstances((prev) => prev.map((i) => (i.id === updated.id ? updated : i)));
      notifications.show({
        title: `Instance ${action}`,
        message: `Phase is now ${updated.phase}.`,
        color: 'teal',
      });
    } catch (err) {
      notifications.show({
        title: `Failed to ${action} instance`,
        message: getErrorMessage(err),
        color: 'red',
      });
    } finally {
      setBusyId(null);
    }
  };

  const confirmDelete = (inst: InstanceView) => {
    modals.openConfirmModal({
      title: 'Delete Instance',
      children: (
        <Text size="sm" c="#334155">
          Delete instance <Code>{shortId(inst.id)}</Code>? Active proxy streams will be closed and
          any linked node will be archived.
        </Text>
      ),
      labels: { confirm: 'Delete Instance', cancel: 'Cancel' },
      confirmProps: { color: 'red' },
      onConfirm: async () => {
        setBusyId(inst.id);
        try {
          await api.deleteInstance(inst.id);
          notifications.show({
            title: 'Instance deleted',
            message: `Deleted ${shortId(inst.id)}.`,
            color: 'teal',
          });
          await loadData();
        } catch (err) {
          notifications.show({
            title: 'Delete failed',
            message: getErrorMessage(err),
            color: 'red',
          });
        } finally {
          setBusyId(null);
        }
      },
    });
  };

  const instancesTable = (
    <Box className="console-table-wrap">
      {loading && instances.length === 0 ? (
        <Group justify="center" py="xl">
          <Loader size="sm" />
        </Group>
      ) : instances.length === 0 ? (
        <Box py="xl" px="md" ta="center">
          <Text size="sm" c="#64748b">
            No compute instances yet. Click &quot;+ Create Instance&quot; to create one.
          </Text>
        </Box>
      ) : (
        <Table>
          <Table.Thead>
            <Table.Tr>
              <Table.Th>Instance ID</Table.Th>
              {isAdmin && <Table.Th>Owner</Table.Th>}
              <Table.Th>Provider</Table.Th>
              <Table.Th>Phase</Table.Th>
              <Table.Th>Linked Node</Table.Th>
              <Table.Th>Spec Limits</Table.Th>
              <Table.Th>Idle / Mounts</Table.Th>
              <Table.Th w={140}>Actions</Table.Th>
            </Table.Tr>
          </Table.Thead>
          <Table.Tbody>
            {instances.map((inst) => {
              const isBusy = busyId === inst.id;
              return (
                <Table.Tr key={inst.id}>
                  <Table.Td>
                    <Stack gap={2}>
                      <Code fz="xs">{shortId(inst.id)}</Code>
                      <Text size="11px" c="#64748b">
                        epoch {inst.leaseEpoch} · desired {inst.desiredState}
                      </Text>
                    </Stack>
                  </Table.Td>
                  {isAdmin && (
                    <Table.Td>
                      <Text size="xs" c="#334155">
                        {formatOwner(inst.ownerId)}
                      </Text>
                    </Table.Td>
                  )}
                  <Table.Td>
                    <Badge size="xs" variant="outline" color="gray">
                      {inst.provider}
                    </Badge>
                  </Table.Td>
                  <Table.Td>
                    <Badge size="xs" variant="light" color={phaseBadgeColor(inst.phase)}>
                      {inst.phase}
                    </Badge>
                  </Table.Td>
                  <Table.Td>
                    {inst.nodeId ? (
                      <Code fz="xs">{shortId(inst.nodeId)}</Code>
                    ) : (
                      <Text size="xs" c="#94a3b8">
                        -
                      </Text>
                    )}
                  </Table.Td>
                  <Table.Td>
                    <Text size="xs" c="#334155">
                      {inst.spec.limits.cpu_milli}m CPU · {inst.spec.limits.memory_mib} MiB ·{' '}
                      {inst.spec.limits.pids} pids
                    </Text>
                  </Table.Td>
                  <Table.Td>
                    <Text size="xs" c="#475569">
                      {inst.spec.idle_suspend_seconds}s idle · {inst.spec.mounts?.length ?? 0}{' '}
                      mounts
                    </Text>
                  </Table.Td>
                  <Table.Td>
                    <Group gap={4} wrap="nowrap">
                      <Tooltip label="Start / Wake">
                        <ActionIcon
                          variant="subtle"
                          color="teal"
                          size="sm"
                          loading={isBusy}
                          disabled={inst.phase === 'running'}
                          onClick={() => void runLifecycle(inst.id, 'start')}
                        >
                          <Play size={13} />
                        </ActionIcon>
                      </Tooltip>
                      <Tooltip label="Suspend">
                        <ActionIcon
                          variant="subtle"
                          color="yellow"
                          size="sm"
                          loading={isBusy}
                          disabled={inst.phase !== 'running'}
                          onClick={() => void runLifecycle(inst.id, 'suspend')}
                        >
                          <Pause size={13} />
                        </ActionIcon>
                      </Tooltip>
                      <Tooltip label="Stop">
                        <ActionIcon
                          variant="subtle"
                          color="gray"
                          size="sm"
                          loading={isBusy}
                          disabled={inst.phase === 'stopped'}
                          onClick={() => void runLifecycle(inst.id, 'stop')}
                        >
                          <Square size={13} />
                        </ActionIcon>
                      </Tooltip>
                      <Tooltip label="Delete instance">
                        <ActionIcon
                          variant="subtle"
                          color="red"
                          size="sm"
                          loading={isBusy}
                          onClick={() => confirmDelete(inst)}
                        >
                          <Trash2 size={13} />
                        </ActionIcon>
                      </Tooltip>
                    </Group>
                  </Table.Td>
                </Table.Tr>
              );
            })}
          </Table.Tbody>
        </Table>
      )}
    </Box>
  );

  const hostsTable = (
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
  );

  return (
    <Stack gap="md">
      <Group justify="space-between" align="center">
        <Title order={3} c="#0f172a">
          {isAdmin ? 'Instances' : 'My Instances'}
        </Title>
        <Group gap="xs">
          <Button
            variant="default"
            leftSection={<RefreshCw size={13} />}
            loading={loading}
            onClick={() => void loadData()}
          >
            Refresh
          </Button>
          <Button leftSection={<Plus size={13} />} onClick={openCreateModal}>
            + Create Instance
          </Button>
        </Group>
      </Group>

      {isAdmin ? (
        <Tabs value={activeTab} onChange={(v) => v && setActiveTab(v)}>
          <Tabs.List mb="md">
            <Tabs.Tab value="instances">Instances</Tabs.Tab>
            <Tabs.Tab value="hosts">Hosts ({hosts.length})</Tabs.Tab>
          </Tabs.List>
          <Tabs.Panel value="instances">{instancesTable}</Tabs.Panel>
          <Tabs.Panel value="hosts">{hostsTable}</Tabs.Panel>
        </Tabs>
      ) : (
        instancesTable
      )}

      <Modal
        opened={createOpen}
        onClose={() => setCreateOpen(false)}
        title="Create Instance"
        size="lg"
      >
        <form onSubmit={handleCreate}>
          <Stack gap="sm">
            {createError && (
              <Alert color="red" variant="light" icon={<AlertCircle size={16} />}>
                {createError}
              </Alert>
            )}

            <Group grow>
              <Select
                label="Provider"
                value={provider}
                onChange={(v) => v && setProvider(v as InstanceProvider)}
                data={[
                  { value: 'sandbox_slot', label: 'sandbox_slot (fixed-container supervisor)' },
                  { value: 'k8s_container', label: 'k8s_container (reserved)' },
                  { value: 'cloud_vm', label: 'cloud_vm (reserved)' },
                ]}
              />
              <Select
                label="Desired State"
                value={desiredState}
                onChange={(v) => v && setDesiredState(v as InstanceDesiredState)}
                data={[
                  { value: 'running', label: 'running' },
                  { value: 'stopped', label: 'stopped' },
                ]}
              />
            </Group>

            <Divider label="Spec — Resource Limits" labelPosition="left" color="#e2e8f0" />

            <Group grow>
              <NumberInput
                label="CPU (millicores)"
                min={100}
                step={250}
                value={cpuMilli}
                onChange={(v) => setCpuMilli(typeof v === 'number' ? v : 1000)}
              />
              <NumberInput
                label="Memory (MiB)"
                min={128}
                step={256}
                value={memoryMib}
                onChange={(v) => setMemoryMib(typeof v === 'number' ? v : 1024)}
              />
              <NumberInput
                label="PIDs Limit"
                min={32}
                step={64}
                value={pids}
                onChange={(v) => setPids(typeof v === 'number' ? v : 256)}
              />
            </Group>

            <NumberInput
              label="Idle Suspend Timeout (seconds)"
              min={60}
              step={60}
              value={idleSuspendSeconds}
              onChange={(v) => setIdleSuspendSeconds(typeof v === 'number' ? v : 1800)}
            />

            <Divider label="Spec — Mounts" labelPosition="left" color="#e2e8f0" />

            <Stack gap="xs">
              {mounts.map((mount, idx) => (
                <Paper
                  key={idx}
                  withBorder
                  p="xs"
                  radius="sm"
                  bg="#f8fafc"
                  style={{ borderColor: '#e2e8f0' }}
                >
                  <Group gap="xs" align="flex-end" wrap="nowrap">
                    <TextInput
                      size="xs"
                      label="Name"
                      placeholder="workspace"
                      value={mount.name}
                      onChange={(e) => updateMountRow(idx, { name: e.currentTarget.value })}
                      w={120}
                    />
                    <TextInput
                      size="xs"
                      label="Source"
                      placeholder="/data/ws"
                      value={mount.source}
                      onChange={(e) => updateMountRow(idx, { source: e.currentTarget.value })}
                      style={{ flex: 1 }}
                    />
                    <TextInput
                      size="xs"
                      label="Target"
                      placeholder="/workspace"
                      value={mount.target}
                      onChange={(e) => updateMountRow(idx, { target: e.currentTarget.value })}
                      style={{ flex: 1 }}
                    />
                    <Switch
                      size="xs"
                      mb={6}
                      label="RO"
                      checked={mount.read_only}
                      onChange={(e) => updateMountRow(idx, { read_only: e.currentTarget.checked })}
                    />
                    <ActionIcon
                      variant="subtle"
                      color="red"
                      size="sm"
                      mb={4}
                      onClick={() => removeMountRow(idx)}
                    >
                      <Trash2 size={13} />
                    </ActionIcon>
                  </Group>
                </Paper>
              ))}
              <Box>
                <Button variant="default" size="xs" leftSection={<Plus size={12} />} onClick={addMountRow}>
                  Add Mount
                </Button>
              </Box>
            </Stack>

            <Switch
              mt={4}
              label="Start immediately after creation"
              checked={startNow}
              onChange={(e) => setStartNow(e.currentTarget.checked)}
            />

            <Group justify="flex-end" mt="xs">
              <Button variant="default" onClick={() => setCreateOpen(false)}>
                Cancel
              </Button>
              <Button type="submit" loading={creating}>
                Create Instance
              </Button>
            </Group>
          </Stack>
        </form>
      </Modal>
    </Stack>
  );
}
