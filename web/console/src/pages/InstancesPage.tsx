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
  Text,
  TextInput,
  Title,
  Tooltip,
} from '@mantine/core';
import { modals } from '@mantine/modals';
import { notifications } from '@mantine/notifications';
import { AlertCircle, Pause, Play, Plus, RefreshCw, Square, Trash2 } from 'lucide-react';
import { useTranslation } from 'react-i18next';
import { api } from '../api';
import { useAuth } from '../auth';
import type {
  InstanceDesiredState,
  InstanceMount,
  InstanceProvider,
  InstanceView,
  UserView,
} from '../types';
import { getErrorMessage, shortId } from '../utils/format';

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
  const { t } = useTranslation();
  const { user } = useAuth();
  const isAdmin = user?.platformRole === 'admin';

  const [loading, setLoading] = useState(true);
  const [instances, setInstances] = useState<InstanceView[]>([]);
  const [users, setUsers] = useState<UserView[]>([]);
  const [busyId, setBusyId] = useState<string | null>(null);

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
      const [instRes, usersRes] = await Promise.all([
        api.listInstances(),
        isAdmin ? api.listUsers() : Promise.resolve([]),
      ]);
      setInstances(instRes);
      setUsers(usersRes);
    } catch (err) {
      notifications.show({
        title: t('instances.toastLoadFailed'),
        message: getErrorMessage(err),
        color: 'red',
      });
    } finally {
      setLoading(false);
    }
  }, [isAdmin, t]);

  useEffect(() => {
    void loadData();
  }, [loadData]);

  const userMap = useMemo(() => {
    const map = new Map<string, UserView>();
    for (const u of users) map.set(u.id, u);
    return map;
  }, [users]);

  const formatOwner = (ownerId: string) => {
    if (user && ownerId === user.id) return user.displayName || user.username || t('common.you');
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
        title: t('instances.toastCreated'),
        message: t('instances.toastCreatedMsg', { provider }),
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
        title: t('instances.toastLifecycle', { action }),
        message: t('instances.toastLifecycleMsg', { phase: updated.phase }),
        color: 'teal',
      });
    } catch (err) {
      notifications.show({
        title: t('instances.toastLifecycleFailed', { action }),
        message: getErrorMessage(err),
        color: 'red',
      });
    } finally {
      setBusyId(null);
    }
  };

  const confirmDelete = (inst: InstanceView) => {
    modals.openConfirmModal({
      title: t('instances.deleteConfirmTitle'),
      children: (
        <Text size="sm" c="#334155">
          {t('instances.deleteConfirmBody', { id: shortId(inst.id) })}
        </Text>
      ),
      labels: { confirm: t('instances.deleteConfirmButton'), cancel: t('common.cancel') },
      confirmProps: { color: 'red' },
      onConfirm: async () => {
        setBusyId(inst.id);
        try {
          await api.deleteInstance(inst.id);
          notifications.show({
            title: t('instances.toastDeleted'),
            message: t('instances.toastDeletedMsg', { id: shortId(inst.id) }),
            color: 'teal',
          });
          await loadData();
        } catch (err) {
          notifications.show({
            title: t('instances.toastDeleteFailed'),
            message: getErrorMessage(err),
            color: 'red',
          });
        } finally {
          setBusyId(null);
        }
      },
    });
  };

  return (
    <Stack gap="md">
      <Group justify="space-between" align="center">
        <Title order={3} c="#0f172a">
          {isAdmin ? t('nav.instances') : t('nav.myInstances')}
        </Title>
        <Group gap="xs">
          <Button
            variant="default"
            leftSection={<RefreshCw size={13} />}
            loading={loading}
            onClick={() => void loadData()}
          >
            {t('common.refresh')}
          </Button>
          <Button leftSection={<Plus size={13} />} onClick={openCreateModal}>
            {t('instances.createButton')}
          </Button>
        </Group>
      </Group>

      <Text size="xs" c="#64748b">
        {t('instances.count', { count: instances.length })}
      </Text>

      <Box className="console-table-wrap">
        {loading && instances.length === 0 ? (
          <Group justify="center" py="xl">
            <Loader size="sm" />
          </Group>
        ) : instances.length === 0 ? (
          <Box py="xl" px="md" ta="center">
            <Text size="sm" c="#64748b">
              {t('instances.empty')}
            </Text>
          </Box>
        ) : (
          <Table>
            <Table.Thead>
              <Table.Tr>
                <Table.Th>{t('instances.colId')}</Table.Th>
                {isAdmin && <Table.Th>{t('instances.colOwner')}</Table.Th>}
                <Table.Th>{t('instances.colProvider')}</Table.Th>
                <Table.Th>{t('instances.colPhase')}</Table.Th>
                <Table.Th>{t('instances.colLinkedNode')}</Table.Th>
                <Table.Th>{t('instances.colLimits')}</Table.Th>
                <Table.Th>{t('instances.colIdleMounts')}</Table.Th>
                <Table.Th w={140}>{t('common.actions')}</Table.Th>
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
                          {t('instances.epochDesired', {
                            epoch: inst.leaseEpoch,
                            desired: inst.desiredState,
                          })}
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
                        {t('instances.limitsSummary', {
                          cpu: inst.spec.limits.cpu_milli,
                          mem: inst.spec.limits.memory_mib,
                          pids: inst.spec.limits.pids,
                        })}
                      </Text>
                    </Table.Td>
                    <Table.Td>
                      <Text size="xs" c="#475569">
                        {t('instances.idleMountsSummary', {
                          idle: inst.spec.idle_suspend_seconds,
                          mounts: inst.spec.mounts?.length ?? 0,
                        })}
                      </Text>
                    </Table.Td>
                    <Table.Td>
                      <Group gap={4} wrap="nowrap">
                        <Tooltip label={t('instances.actionStart')}>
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
                        <Tooltip label={t('instances.actionSuspend')}>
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
                        <Tooltip label={t('instances.actionStop')}>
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
                        <Tooltip label={t('instances.actionDelete')}>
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

      <Modal
        opened={createOpen}
        onClose={() => setCreateOpen(false)}
        title={t('instances.createModalTitle')}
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
                label={t('instances.fieldProvider')}
                value={provider}
                onChange={(v) => v && setProvider(v as InstanceProvider)}
                data={[
                  { value: 'sandbox_slot', label: t('instances.providerSandboxSlot') },
                  { value: 'k8s_container', label: t('instances.providerK8s') },
                  { value: 'cloud_vm', label: t('instances.providerCloudVm') },
                ]}
              />
              <Select
                label={t('instances.fieldDesiredState')}
                value={desiredState}
                onChange={(v) => v && setDesiredState(v as InstanceDesiredState)}
                data={[
                  { value: 'running', label: 'running' },
                  { value: 'stopped', label: 'stopped' },
                ]}
              />
            </Group>

            <Divider label={t('instances.sectionLimits')} labelPosition="left" color="#e2e8f0" />

            <Group grow>
              <NumberInput
                label={t('instances.fieldCpu')}
                min={100}
                step={250}
                value={cpuMilli}
                onChange={(v) => setCpuMilli(typeof v === 'number' ? v : 1000)}
              />
              <NumberInput
                label={t('instances.fieldMemory')}
                min={128}
                step={256}
                value={memoryMib}
                onChange={(v) => setMemoryMib(typeof v === 'number' ? v : 1024)}
              />
              <NumberInput
                label={t('instances.fieldPids')}
                min={32}
                step={64}
                value={pids}
                onChange={(v) => setPids(typeof v === 'number' ? v : 256)}
              />
            </Group>

            <NumberInput
              label={t('instances.fieldIdleSuspend')}
              min={60}
              step={60}
              value={idleSuspendSeconds}
              onChange={(v) => setIdleSuspendSeconds(typeof v === 'number' ? v : 1800)}
            />

            <Divider label={t('instances.sectionMounts')} labelPosition="left" color="#e2e8f0" />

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
                      label={t('instances.mountName')}
                      placeholder="workspace"
                      value={mount.name}
                      onChange={(e) => updateMountRow(idx, { name: e.currentTarget.value })}
                      w={120}
                    />
                    <TextInput
                      size="xs"
                      label={t('instances.mountSource')}
                      placeholder="/data/ws"
                      value={mount.source}
                      onChange={(e) => updateMountRow(idx, { source: e.currentTarget.value })}
                      style={{ flex: 1 }}
                    />
                    <TextInput
                      size="xs"
                      label={t('instances.mountTarget')}
                      placeholder="/workspace"
                      value={mount.target}
                      onChange={(e) => updateMountRow(idx, { target: e.currentTarget.value })}
                      style={{ flex: 1 }}
                    />
                    <Switch
                      size="xs"
                      mb={6}
                      label={t('instances.mountRo')}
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
                <Button
                  variant="default"
                  size="xs"
                  leftSection={<Plus size={12} />}
                  onClick={addMountRow}
                >
                  {t('instances.addMount')}
                </Button>
              </Box>
            </Stack>

            <Switch
              mt={4}
              label={t('instances.startNow')}
              checked={startNow}
              onChange={(e) => setStartNow(e.currentTarget.checked)}
            />

            <Group justify="flex-end" mt="xs">
              <Button variant="default" onClick={() => setCreateOpen(false)}>
                {t('common.cancel')}
              </Button>
              <Button type="submit" loading={creating}>
                {t('instances.submitCreate')}
              </Button>
            </Group>
          </Stack>
        </form>
      </Modal>
    </Stack>
  );
}
