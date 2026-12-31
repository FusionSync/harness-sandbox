import { useCallback, useEffect, useMemo, useState } from 'react';
import {
  ActionIcon,
  Alert,
  Badge,
  Box,
  Button,
  Code,
  Divider,
  Drawer,
  Group,
  Loader,
  Modal,
  Paper,
  SegmentedControl,
  Stack,
  Table,
  Text,
  TextInput,
  Title,
  Tooltip,
} from '@mantine/core';
import { modals } from '@mantine/modals';
import { notifications } from '@mantine/notifications';
import {
  AlertCircle,
  Archive,
  Ban,
  KeyRound,
  PauseCircle,
  Pencil,
  PlayCircle,
  RefreshCw,
  Search,
  Share2,
  ShieldCheck,
  Trash2,
} from 'lucide-react';
import { useTranslation } from 'react-i18next';
import { api } from '../api';
import { useAuth } from '../auth';
import { PairingModal } from '../components/PairingModal';
import { PolicyRuleModal } from '../components/PolicyRuleModal';
import type {
  DomainCapabilities,
  InstanceView,
  NodeStatus,
  NodeView,
  PolicyRuleView,
  UserView,
} from '../types';
import { formatDateTime, formatRelativeTime, getErrorMessage, shortId } from '../utils/format';

function isPauseRule(rule: PolicyRuleView, nodeId: string): boolean {
  return (
    rule.source === 'owner' &&
    rule.domain === 'mesh' &&
    rule.subjectType === 'any' &&
    rule.subjectId === '*' &&
    rule.resourceType === 'node' &&
    rule.resourceId === nodeId &&
    rule.action === 'connect' &&
    rule.effect === 'deny'
  );
}

function isBanRule(rule: PolicyRuleView, nodeId: string): boolean {
  return (
    rule.source === 'admin' &&
    rule.domain === '*' &&
    rule.subjectType === 'any' &&
    rule.subjectId === '*' &&
    rule.resourceType === 'node' &&
    rule.resourceId === nodeId &&
    rule.action === '*' &&
    rule.effect === 'deny'
  );
}

function extractReason(rule: PolicyRuleView): string {
  const reason = rule.extra?.reason;
  return typeof reason === 'string' ? reason : '';
}

function phaseColor(phase: string): string {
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

export function NodesPage() {
  const { t, i18n } = useTranslation();
  const { user } = useAuth();
  const isAdmin = user?.platformRole === 'admin';

  const [statusFilter, setStatusFilter] = useState<NodeStatus>('active');
  const [search, setSearch] = useState('');
  const [loading, setLoading] = useState(true);
  const [nodes, setNodes] = useState<NodeView[]>([]);
  const [instances, setInstances] = useState<InstanceView[]>([]);
  const [users, setUsers] = useState<UserView[]>([]);
  const [capabilities, setCapabilities] = useState<DomainCapabilities[]>([]);
  const [allNodePolicies, setAllNodePolicies] = useState<PolicyRuleView[]>([]);

  const [pairingOpen, setPairingOpen] = useState(false);
  const [selectedNodeId, setSelectedNodeId] = useState<string | null>(null);
  const [drawerPolicies, setDrawerPolicies] = useState<PolicyRuleView[]>([]);
  const [drawerLoading, setDrawerLoading] = useState(false);
  const [editName, setEditName] = useState('');
  const [savingName, setSavingName] = useState(false);
  const [actionBusy, setActionBusy] = useState(false);

  const [shareOpen, setShareOpen] = useState(false);
  const [editingDrawerRule, setEditingDrawerRule] = useState<PolicyRuleView | null>(null);
  const [banOpen, setBanOpen] = useState(false);
  const [banReason, setBanReason] = useState('');

  const loadData = useCallback(async () => {
    setLoading(true);
    try {
      const [nodesRes, instancesRes, capsRes, policiesRes, usersRes] = await Promise.all([
        api.listNodes({ status: statusFilter }),
        api.listInstances(),
        api.listCapabilities(),
        api.listPolicies({ resource_type: 'node' }),
        isAdmin ? api.listUsers() : Promise.resolve([]),
      ]);
      setNodes(nodesRes);
      setInstances(instancesRes);
      setCapabilities(capsRes);
      setAllNodePolicies(policiesRes);
      setUsers(usersRes);
    } catch (err) {
      notifications.show({
        title: t('nodes.toastLoadFailed'),
        message: getErrorMessage(err),
        color: 'red',
      });
    } finally {
      setLoading(false);
    }
  }, [statusFilter, isAdmin, i18n.language, t]);

  useEffect(() => {
    void loadData();
  }, [loadData]);

  const selectedNode = useMemo(
    () => nodes.find((n) => n.id === selectedNodeId) ?? null,
    [nodes, selectedNodeId],
  );

  const loadDrawerPolicies = useCallback(async (nodeId: string) => {
    setDrawerLoading(true);
    try {
      const rules = await api.listPolicies({ resource_type: 'node', resource_id: nodeId });
      setDrawerPolicies(rules);
    } catch {
      setDrawerPolicies([]);
    } finally {
      setDrawerLoading(false);
    }
  }, []);

  useEffect(() => {
    if (selectedNode) {
      setEditName(selectedNode.displayName);
      void loadDrawerPolicies(selectedNode.id);
    } else {
      setDrawerPolicies([]);
    }
  }, [selectedNode, loadDrawerPolicies]);

  const userMap = useMemo(() => {
    const map = new Map<string, UserView>();
    for (const u of users) map.set(u.id, u);
    return map;
  }, [users]);

  const instanceByNodeId = useMemo(() => {
    const map = new Map<string, InstanceView>();
    for (const inst of instances) {
      if (inst.nodeId) {
        map.set(inst.nodeId, inst);
      }
    }
    return map;
  }, [instances]);

  const formatOwner = useCallback(
    (ownerId: string) => {
      if (user && ownerId === user.id) {
        return user.displayName || user.username || t('common.you');
      }
      const found = userMap.get(ownerId);
      if (found) {
        return found.displayName || found.username || found.authSubject;
      }
      return shortId(ownerId);
    },
    [user, userMap, t],
  );

  const filteredNodes = useMemo(() => {
    const q = search.trim().toLowerCase();
    if (!q) return nodes;
    return nodes.filter((n) => {
      const ownerLabel = formatOwner(n.ownerId).toLowerCase();
      return (
        n.displayName.toLowerCase().includes(q) ||
        n.deviceNetId.toLowerCase().includes(q) ||
        n.id.toLowerCase().includes(q) ||
        ownerLabel.includes(q) ||
        n.capabilities.some((c) => c.toLowerCase().includes(q))
      );
    });
  }, [nodes, search, formatOwner]);

  const activePauseRule = useMemo(
    () => (selectedNode ? drawerPolicies.find((r) => isPauseRule(r, selectedNode.id)) ?? null : null),
    [drawerPolicies, selectedNode],
  );

  const activeBanRule = useMemo(
    () => (selectedNode ? drawerPolicies.find((r) => isBanRule(r, selectedNode.id)) ?? null : null),
    [drawerPolicies, selectedNode],
  );

  const handleSaveName = async () => {
    if (!selectedNode) return;
    const trimmed = editName.trim();
    if (!trimmed || trimmed === selectedNode.displayName) return;
    setSavingName(true);
    try {
      const updated = await api.updateNode(selectedNode.id, { displayName: trimmed });
      setNodes((prev) => prev.map((n) => (n.id === updated.id ? updated : n)));
      notifications.show({
        title: t('nodes.toastUpdated'),
        message: t('nodes.toastRenamed', { name: updated.displayName }),
        color: 'teal',
      });
    } catch (err) {
      notifications.show({
        title: t('nodes.toastRenameFailed'),
        message: getErrorMessage(err),
        color: 'red',
      });
    } finally {
      setSavingName(false);
    }
  };

  const handleTogglePause = async () => {
    if (!selectedNode) return;
    setActionBusy(true);
    try {
      if (activePauseRule) {
        await api.deletePolicy(activePauseRule.id);
        notifications.show({
          title: t('nodes.toastResumed'),
          message: t('nodes.toastResumedMsg', { name: selectedNode.displayName }),
          color: 'teal',
        });
      } else {
        await api.upsertPolicy({
          source: 'owner',
          domain: 'mesh',
          subjectType: 'any',
          subjectId: '*',
          resourceType: 'node',
          resourceId: selectedNode.id,
          action: 'connect',
          effect: 'deny',
          extra: { reason: 'remote_access_paused' },
        });
        notifications.show({
          title: t('nodes.toastPaused'),
          message: t('nodes.toastPausedMsg', { name: selectedNode.displayName }),
          color: 'yellow',
        });
      }
      await Promise.all([loadDrawerPolicies(selectedNode.id), loadData()]);
    } catch (err) {
      notifications.show({
        title: t('nodes.toastActionFailed'),
        message: getErrorMessage(err),
        color: 'red',
      });
    } finally {
      setActionBusy(false);
    }
  };

  const handleBanSubmit = async () => {
    if (!selectedNode) return;
    setActionBusy(true);
    try {
      await api.upsertPolicy({
        source: 'admin',
        domain: '*',
        subjectType: 'any',
        subjectId: '*',
        resourceType: 'node',
        resourceId: selectedNode.id,
        action: '*',
        effect: 'deny',
        extra: { reason: banReason.trim() || 'banned_by_admin' },
      });
      setBanOpen(false);
      setBanReason('');
      notifications.show({
        title: t('nodes.toastBanned'),
        message: t('nodes.toastBannedMsg', { name: selectedNode.displayName }),
        color: 'red',
      });
      await Promise.all([loadDrawerPolicies(selectedNode.id), loadData()]);
    } catch (err) {
      notifications.show({
        title: t('nodes.toastBanFailed'),
        message: getErrorMessage(err),
        color: 'red',
      });
    } finally {
      setActionBusy(false);
    }
  };

  const handleUnban = async () => {
    if (!selectedNode || !activeBanRule) return;
    setActionBusy(true);
    try {
      await api.deletePolicy(activeBanRule.id);
      notifications.show({
        title: t('nodes.toastUnbanned'),
        message: t('nodes.toastUnbannedMsg', { name: selectedNode.displayName }),
        color: 'teal',
      });
      await Promise.all([loadDrawerPolicies(selectedNode.id), loadData()]);
    } catch (err) {
      notifications.show({
        title: t('nodes.toastUnbanFailed'),
        message: getErrorMessage(err),
        color: 'red',
      });
    } finally {
      setActionBusy(false);
    }
  };

  const confirmArchive = () => {
    if (!selectedNode) return;
    modals.openConfirmModal({
      title: t('nodes.archiveConfirmTitle'),
      children: (
        <Text size="sm" c="#334155">
          {t('nodes.archiveConfirmBody', { name: selectedNode.displayName })}
        </Text>
      ),
      labels: { confirm: t('nodes.archiveConfirmButton'), cancel: t('common.cancel') },
      confirmProps: { color: 'red' },
      onConfirm: async () => {
        try {
          await api.archiveNode(selectedNode.id);
          notifications.show({
            title: t('nodes.toastArchived'),
            message: t('nodes.toastArchivedMsg', { name: selectedNode.displayName }),
            color: 'teal',
          });
          setSelectedNodeId(null);
          await loadData();
        } catch (err) {
          notifications.show({
            title: t('nodes.toastArchiveFailed'),
            message: getErrorMessage(err),
            color: 'red',
          });
        }
      },
    });
  };

  const handleDeleteDrawerRule = async (rule: PolicyRuleView) => {
    if (!selectedNode) return;
    try {
      await api.deletePolicy(rule.id);
      notifications.show({
        title: t('policies.toastDeleted'),
        message: t('policies.toastDeletedMsg', { domain: rule.domain, action: rule.action }),
        color: 'teal',
      });
      await Promise.all([loadDrawerPolicies(selectedNode.id), loadData()]);
    } catch (err) {
      notifications.show({
        title: t('policies.toastDeleteFailed'),
        message: getErrorMessage(err),
        color: 'red',
      });
    }
  };

  const selectedLinkedInstance = selectedNode ? instanceByNodeId.get(selectedNode.id) : undefined;
  const canEditSelectedNode =
    selectedNode && selectedNode.status === 'active' && (isAdmin || selectedNode.ownerId === user?.id);

  return (
    <Stack gap="md">
      <Group justify="space-between" align="center">
        <Title order={3} c="#0f172a">
          {isAdmin ? t('nav.nodes') : t('nav.myNodes')}
        </Title>
        <Group gap="xs">
          <Button
            variant="default"
            leftSection={<RefreshCw size={13} />}
            onClick={() => void loadData()}
            loading={loading}
          >
            {t('common.refresh')}
          </Button>
          <Button leftSection={<KeyRound size={13} />} onClick={() => setPairingOpen(true)}>
            {t('nodes.addPairingCode')}
          </Button>
        </Group>
      </Group>

      <Group justify="space-between" align="center" wrap="wrap" gap="sm">
        <TextInput
          placeholder={t('nodes.searchPlaceholder')}
          leftSection={<Search size={14} />}
          size="xs"
          w={340}
          value={search}
          onChange={(e) => setSearch(e.currentTarget.value)}
        />
        <SegmentedControl
          size="xs"
          value={statusFilter}
          onChange={(v) => setStatusFilter(v as NodeStatus)}
          data={[
            { label: t('nodes.filterActive'), value: 'active' },
            { label: t('nodes.filterArchived'), value: 'archived' },
          ]}
        />
      </Group>

      <Box className="console-table-wrap">
        {loading && nodes.length === 0 ? (
          <Group justify="center" py="xl">
            <Loader size="sm" />
          </Group>
        ) : filteredNodes.length === 0 ? (
          <Box py="xl" px="md" ta="center">
            <Text size="sm" c="#64748b">
              {statusFilter === 'active' ? t('nodes.emptyActive') : t('nodes.emptyArchived')}
            </Text>
          </Box>
        ) : (
          <Table>
            <Table.Thead>
              <Table.Tr>
                <Table.Th>{t('nodes.colName')}</Table.Th>
                <Table.Th>{t('nodes.colStatus')}</Table.Th>
                <Table.Th>{t('nodes.colOwner')}</Table.Th>
                <Table.Th>{t('nodes.colCapabilities')}</Table.Th>
                <Table.Th>{t('nodes.colLinkedInstance')}</Table.Th>
                <Table.Th>{t('nodes.colDeviceNetId')}</Table.Th>
              </Table.Tr>
            </Table.Thead>
            <Table.Tbody>
              {filteredNodes.map((node) => {
                const linkedInst = instanceByNodeId.get(node.id);
                const paused = allNodePolicies.some((r) => isPauseRule(r, node.id));
                const banned = allNodePolicies.some((r) => isBanRule(r, node.id));
                const online = node.presence === 'online';
                return (
                  <Table.Tr
                    key={node.id}
                    className="console-row-clickable"
                    onClick={() => setSelectedNodeId(node.id)}
                  >
                    <Table.Td>
                      <Group gap={6} wrap="nowrap">
                        <Text size="sm" fw={500} c="#0f172a">
                          {node.displayName || shortId(node.id)}
                        </Text>
                        {banned && (
                          <Badge size="xs" color="red" variant="light">
                            {t('nodes.badgeBanned')}
                          </Badge>
                        )}
                        {paused && (
                          <Badge size="xs" color="yellow" variant="light">
                            {t('nodes.badgePaused')}
                          </Badge>
                        )}
                      </Group>
                    </Table.Td>
                    <Table.Td>
                      <Group gap={6} wrap="nowrap">
                        <span
                          className="status-dot"
                          style={{
                            backgroundColor:
                              node.status === 'archived'
                                ? '#94a3b8'
                                : online
                                  ? '#10b981'
                                  : '#cbd5e1',
                          }}
                        />
                        <Text size="xs" c={online ? '#0f172a' : '#64748b'}>
                          {node.status === 'archived'
                            ? t('nodes.statusArchived')
                            : online
                              ? t('nodes.statusOnline')
                              : t('nodes.statusOffline')}
                        </Text>
                      </Group>
                    </Table.Td>
                    <Table.Td>
                      <Text size="xs" c="#334155">
                        {formatOwner(node.ownerId)}
                      </Text>
                    </Table.Td>
                    <Table.Td>
                      {node.capabilities.length > 0 ? (
                        <Group gap={4} wrap="wrap">
                          {node.capabilities.map((cap) => (
                            <Badge key={cap} size="xs" variant="outline" color="gray">
                              {cap}
                            </Badge>
                          ))}
                        </Group>
                      ) : (
                        <Text size="xs" c="#94a3b8">
                          -
                        </Text>
                      )}
                    </Table.Td>
                    <Table.Td>
                      {linkedInst ? (
                        <Group gap={6} wrap="nowrap">
                          <Code fz="xs">{shortId(linkedInst.id)}</Code>
                          <Badge size="xs" variant="light" color={phaseColor(linkedInst.phase)}>
                            {linkedInst.phase}
                          </Badge>
                        </Group>
                      ) : (
                        <Text size="xs" c="#94a3b8">
                          -
                        </Text>
                      )}
                    </Table.Td>
                    <Table.Td>
                      <Code fz="xs">{node.deviceNetId}</Code>
                    </Table.Td>
                  </Table.Tr>
                );
              })}
            </Table.Tbody>
          </Table>
        )}
      </Box>

      <Drawer
        opened={Boolean(selectedNode)}
        onClose={() => setSelectedNodeId(null)}
        title={
          selectedNode
            ? selectedNode.displayName || t('nodes.drawerDefaultTitle')
            : t('nodes.drawerDefaultTitle')
        }
        size="lg"
      >
        {selectedNode && (
          <Stack gap="md">
            {activeBanRule && (
              <Alert
                color="red"
                variant="light"
                icon={<Ban size={16} />}
                title={t('nodes.bannedAlertTitle')}
              >
                {t('nodes.bannedAlertReason', {
                  reason: extractReason(activeBanRule) || t('nodes.bannedAlertFallback'),
                })}
              </Alert>
            )}

            {activePauseRule && (
              <Alert
                color="yellow"
                variant="light"
                icon={<PauseCircle size={16} />}
                title={t('nodes.pausedAlertTitle')}
              >
                {t('nodes.pausedAlertDesc')}
              </Alert>
            )}

            {canEditSelectedNode && (
              <Paper withBorder p="sm" radius="sm" style={{ borderColor: '#e2e8f0' }}>
                <Stack gap="xs">
                  <Text size="xs" fw={600} c="#475569" tt="uppercase">
                    {t('nodes.displayNameSection')}
                  </Text>
                  <Group gap="xs" align="flex-end">
                    <TextInput
                      size="xs"
                      style={{ flex: 1 }}
                      value={editName}
                      onChange={(e) => setEditName(e.currentTarget.value)}
                    />
                    <Button
                      size="xs"
                      loading={savingName}
                      disabled={!editName.trim() || editName.trim() === selectedNode.displayName}
                      onClick={() => void handleSaveName()}
                    >
                      {t('nodes.saveName')}
                    </Button>
                  </Group>
                </Stack>
              </Paper>
            )}

            {canEditSelectedNode && (
              <Group gap="xs" wrap="wrap">
                <Button
                  variant="default"
                  leftSection={<Share2 size={13} />}
                  onClick={() => setShareOpen(true)}
                >
                  {t('nodes.shareAccess')}
                </Button>
                <Button
                  variant="default"
                  loading={actionBusy}
                  leftSection={
                    activePauseRule ? <PlayCircle size={13} /> : <PauseCircle size={13} />
                  }
                  onClick={() => void handleTogglePause()}
                >
                  {activePauseRule ? t('nodes.resumeRemoteAccess') : t('nodes.pauseRemoteAccess')}
                </Button>
                {isAdmin &&
                  (activeBanRule ? (
                    <Button
                      variant="light"
                      color="teal"
                      loading={actionBusy}
                      leftSection={<ShieldCheck size={13} />}
                      onClick={() => void handleUnban()}
                    >
                      {t('nodes.unbanNode')}
                    </Button>
                  ) : (
                    <Button
                      variant="light"
                      color="red"
                      leftSection={<Ban size={13} />}
                      onClick={() => setBanOpen(true)}
                    >
                      {t('nodes.banNode')}
                    </Button>
                  ))}
                <Button
                  variant="outline"
                  color="red"
                  leftSection={<Archive size={13} />}
                  onClick={confirmArchive}
                >
                  {t('nodes.archiveNode')}
                </Button>
              </Group>
            )}

            <Divider color="#e2e8f0" />

            <Stack gap={6}>
              <Text size="xs" fw={600} c="#475569" tt="uppercase">
                {t('nodes.metadataSection')}
              </Text>
              <Table withRowBorders={false} verticalSpacing={4} horizontalSpacing={0}>
                <Table.Tbody>
                  <Table.Tr>
                    <Table.Td w={140} c="#64748b" fz="xs">
                      {t('nodes.fieldNodeId')}
                    </Table.Td>
                    <Table.Td>
                      <Code fz="xs">{selectedNode.id}</Code>
                    </Table.Td>
                  </Table.Tr>
                  <Table.Tr>
                    <Table.Td c="#64748b" fz="xs">
                      {t('nodes.fieldDeviceNetId')}
                    </Table.Td>
                    <Table.Td>
                      <Code fz="xs">{selectedNode.deviceNetId}</Code>
                    </Table.Td>
                  </Table.Tr>
                  <Table.Tr>
                    <Table.Td c="#64748b" fz="xs">
                      {t('nodes.fieldStatusPresence')}
                    </Table.Td>
                    <Table.Td>
                      <Group gap="xs">
                        <Badge
                          size="xs"
                          color={selectedNode.status === 'active' ? 'teal' : 'gray'}
                          variant="light"
                        >
                          {selectedNode.status === 'active'
                            ? t('nodes.statusActive')
                            : t('nodes.statusArchived')}
                        </Badge>
                        <Badge
                          size="xs"
                          color={selectedNode.presence === 'online' ? 'teal' : 'gray'}
                          variant="outline"
                        >
                          {selectedNode.presence === 'online'
                            ? t('nodes.statusOnline')
                            : t('nodes.statusOffline')}
                        </Badge>
                      </Group>
                    </Table.Td>
                  </Table.Tr>
                  <Table.Tr>
                    <Table.Td c="#64748b" fz="xs">
                      {t('nodes.fieldOwner')}
                    </Table.Td>
                    <Table.Td fz="xs">
                      {formatOwner(selectedNode.ownerId)} (
                      <Code fz="xs">{shortId(selectedNode.ownerId)}</Code>)
                    </Table.Td>
                  </Table.Tr>
                  <Table.Tr>
                    <Table.Td c="#64748b" fz="xs">
                      {t('nodes.fieldBootId')}
                    </Table.Td>
                    <Table.Td fz="xs">
                      {selectedNode.bootId ? <Code fz="xs">{selectedNode.bootId}</Code> : '-'}
                    </Table.Td>
                  </Table.Tr>
                  <Table.Tr>
                    <Table.Td c="#64748b" fz="xs">
                      {t('nodes.fieldLastSeen')}
                    </Table.Td>
                    <Table.Td fz="xs">
                      {selectedNode.lastSeenAt
                        ? `${formatRelativeTime(selectedNode.lastSeenAt)} (${formatDateTime(selectedNode.lastSeenAt)})`
                        : t('common.never')}
                    </Table.Td>
                  </Table.Tr>
                  <Table.Tr>
                    <Table.Td c="#64748b" fz="xs">
                      {t('nodes.fieldEndpoints')}
                    </Table.Td>
                    <Table.Td fz="xs">
                      {selectedNode.endpoints && selectedNode.endpoints.length > 0 ? (
                        <Stack gap={2}>
                          {selectedNode.endpoints.map((ep) => (
                            <Code key={ep} fz="xs">
                              {ep}
                            </Code>
                          ))}
                        </Stack>
                      ) : (
                        '-'
                      )}
                    </Table.Td>
                  </Table.Tr>
                  <Table.Tr>
                    <Table.Td c="#64748b" fz="xs">
                      {t('nodes.fieldCreated')}
                    </Table.Td>
                    <Table.Td fz="xs">{formatDateTime(selectedNode.createdAt)}</Table.Td>
                  </Table.Tr>
                </Table.Tbody>
              </Table>
            </Stack>

            <Divider color="#e2e8f0" />

            <Stack gap={6}>
              <Text size="xs" fw={600} c="#475569" tt="uppercase">
                {t('nodes.linkedInstanceSection')}
              </Text>
              {selectedLinkedInstance ? (
                <Paper withBorder p="sm" radius="sm" bg="#f8fafc" style={{ borderColor: '#e2e8f0' }}>
                  <Group justify="space-between" mb={4}>
                    <Code fz="xs">{selectedLinkedInstance.id}</Code>
                    <Badge
                      size="xs"
                      variant="light"
                      color={phaseColor(selectedLinkedInstance.phase)}
                    >
                      {selectedLinkedInstance.phase}
                    </Badge>
                  </Group>
                  <Text size="xs" c="#475569">
                    {t('nodes.linkedInstanceDetail', {
                      provider: selectedLinkedInstance.provider,
                      desired: selectedLinkedInstance.desiredState,
                      epoch: selectedLinkedInstance.leaseEpoch,
                    })}
                  </Text>
                </Paper>
              ) : (
                <Text size="xs" c="#64748b">
                  {t('nodes.noLinkedInstance')}
                </Text>
              )}
            </Stack>

            <Divider color="#e2e8f0" />

            <Stack gap={6}>
              <Text size="xs" fw={600} c="#475569" tt="uppercase">
                {t('nodes.activePoliciesSection', { count: drawerPolicies.length })}
              </Text>
              {drawerLoading ? (
                <Loader size="xs" />
              ) : drawerPolicies.length === 0 ? (
                <Text size="xs" c="#64748b">
                  {t('nodes.noNodePolicies')}
                </Text>
              ) : (
                <Stack gap="xs">
                  {drawerPolicies.map((rule) => {
                    const ruleReason = extractReason(rule);
                    const canModify =
                      isAdmin || (rule.source === 'owner' && rule.createdBy === user?.id);
                    const lockReason = !canModify
                      ? rule.source !== 'owner'
                        ? t('policies.protectedByPriority', { source: rule.source })
                        : t('policies.onlyOwnRules')
                      : undefined;
                    return (
                      <Paper
                        key={rule.id}
                        withBorder
                        p="xs"
                        radius="sm"
                        style={{ borderColor: '#e2e8f0' }}
                      >
                        <Group justify="space-between" align="flex-start" wrap="nowrap">
                          <Stack gap={4}>
                            <Group gap={6}>
                              <Badge
                                size="xs"
                                color={rule.effect === 'allow' ? 'teal' : 'red'}
                                variant="light"
                              >
                                {rule.effect.toUpperCase()}
                              </Badge>
                              <Badge
                                size="xs"
                                color={
                                  rule.source === 'admin'
                                    ? 'dark'
                                    : rule.source === 'external'
                                      ? 'blue'
                                      : 'gray'
                                }
                                variant="outline"
                              >
                                {rule.source}
                              </Badge>
                              <Code fz="xs">
                                {rule.domain}:{rule.action}
                              </Code>
                            </Group>
                            <Text size="xs" c="#475569">
                              {t('nodes.subjectLabel', {
                                subject:
                                  rule.subjectType === 'any'
                                    ? t('nodes.subjectAny')
                                    : formatOwner(rule.subjectId),
                              })}
                              {ruleReason ? t('nodes.reasonSuffix', { reason: ruleReason }) : ''}
                            </Text>
                          </Stack>
                          <Group gap={4} wrap="nowrap">
                            <Tooltip label={canModify ? t('policies.editTooltip') : lockReason}>
                              <span>
                                <ActionIcon
                                  variant="subtle"
                                  color="gray"
                                  size="sm"
                                  disabled={!canModify}
                                  onClick={() => {
                                    setEditingDrawerRule(rule);
                                    setShareOpen(true);
                                  }}
                                >
                                  <Pencil size={13} />
                                </ActionIcon>
                              </span>
                            </Tooltip>
                            <Tooltip label={canModify ? t('policies.deleteTooltip') : lockReason}>
                              <span>
                                <ActionIcon
                                  variant="subtle"
                                  color="red"
                                  size="sm"
                                  disabled={!canModify}
                                  onClick={() => void handleDeleteDrawerRule(rule)}
                                >
                                  <Trash2 size={13} />
                                </ActionIcon>
                              </span>
                            </Tooltip>
                          </Group>
                        </Group>
                      </Paper>
                    );
                  })}
                </Stack>
              )}
            </Stack>
          </Stack>
        )}
      </Drawer>

      <PairingModal opened={pairingOpen} onClose={() => setPairingOpen(false)} />

      {selectedNode && (
        <PolicyRuleModal
          opened={shareOpen}
          onClose={() => {
            setShareOpen(false);
            setEditingDrawerRule(null);
          }}
          onSaved={() => {
            void loadDrawerPolicies(selectedNode.id);
            void loadData();
          }}
          isAdmin={isAdmin}
          capabilities={capabilities}
          users={users}
          nodes={nodes}
          instances={instances}
          editingRule={editingDrawerRule}
          title={
            editingDrawerRule
              ? t('nodes.editRuleModalTitle', { name: selectedNode.displayName })
              : t('nodes.shareModalTitle', { name: selectedNode.displayName })
          }
          prefill={
            editingDrawerRule
              ? undefined
              : {
                  source: isAdmin ? 'admin' : 'owner',
                  domain: 'mesh',
                  action: 'connect',
                  subjectType: 'user',
                  resourceType: 'node',
                  resourceId: selectedNode.id,
                  effect: 'allow',
                  lockResource: true,
                }
          }
        />
      )}

      <Modal
        opened={banOpen}
        onClose={() => setBanOpen(false)}
        title={t('nodes.banModalTitle', { name: selectedNode?.displayName ?? '' })}
        size="sm"
      >
        <Stack gap="sm">
          <Alert color="red" variant="light" icon={<AlertCircle size={16} />}>
            {t('nodes.banModalAlert')}
          </Alert>
          <TextInput
            label={t('nodes.banReasonLabel')}
            placeholder={t('nodes.banReasonPlaceholder')}
            value={banReason}
            onChange={(e) => setBanReason(e.currentTarget.value)}
          />
          <Group justify="flex-end" mt="xs">
            <Button variant="default" onClick={() => setBanOpen(false)}>
              {t('common.cancel')}
            </Button>
            <Button color="red" loading={actionBusy} onClick={() => void handleBanSubmit()}>
              {t('nodes.confirmBan')}
            </Button>
          </Group>
        </Stack>
      </Modal>
    </Stack>
  );
}
