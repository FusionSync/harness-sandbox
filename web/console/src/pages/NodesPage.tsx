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
        title: 'Failed to load nodes',
        message: getErrorMessage(err),
        color: 'red',
      });
    } finally {
      setLoading(false);
    }
  }, [statusFilter, isAdmin]);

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
        return user.displayName || user.username || 'You';
      }
      const found = userMap.get(ownerId);
      if (found) {
        return found.displayName || found.username || found.authSubject;
      }
      return shortId(ownerId);
    },
    [user, userMap],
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
        title: 'Node updated',
        message: `Renamed to "${updated.displayName}".`,
        color: 'teal',
      });
    } catch (err) {
      notifications.show({
        title: 'Rename failed',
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
          title: 'Remote access resumed',
          message: `Removed remote access pause on ${selectedNode.displayName}.`,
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
          title: 'Remote access paused',
          message: `Incoming mesh:connect signals to ${selectedNode.displayName} are now denied.`,
          color: 'yellow',
        });
      }
      await Promise.all([loadDrawerPolicies(selectedNode.id), loadData()]);
    } catch (err) {
      notifications.show({
        title: 'Action failed',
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
        title: 'Node banned',
        message: `Admin deny rule applied to ${selectedNode.displayName}.`,
        color: 'red',
      });
      await Promise.all([loadDrawerPolicies(selectedNode.id), loadData()]);
    } catch (err) {
      notifications.show({
        title: 'Ban failed',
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
        title: 'Node unbanned',
        message: `Removed admin ban on ${selectedNode.displayName}.`,
        color: 'teal',
      });
      await Promise.all([loadDrawerPolicies(selectedNode.id), loadData()]);
    } catch (err) {
      notifications.show({
        title: 'Unban failed',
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
      title: 'Archive Node',
      children: (
        <Text size="sm" c="#334155">
          Archive <Code>{selectedNode.displayName}</Code>? Archived nodes cannot re-register or
          accept connections, while audit history is preserved.
        </Text>
      ),
      labels: { confirm: 'Archive Node', cancel: 'Cancel' },
      confirmProps: { color: 'red' },
      onConfirm: async () => {
        try {
          await api.archiveNode(selectedNode.id);
          notifications.show({
            title: 'Node archived',
            message: `${selectedNode.displayName} has been archived.`,
            color: 'teal',
          });
          setSelectedNodeId(null);
          await loadData();
        } catch (err) {
          notifications.show({
            title: 'Archive failed',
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
        title: 'Policy rule deleted',
        message: `Removed ${rule.domain}:${rule.action} rule.`,
        color: 'teal',
      });
      await Promise.all([loadDrawerPolicies(selectedNode.id), loadData()]);
    } catch (err) {
      notifications.show({
        title: 'Delete failed',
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
          {isAdmin ? 'Nodes' : 'My Nodes'}
        </Title>
        <Group gap="xs">
          <Button
            variant="default"
            leftSection={<RefreshCw size={13} />}
            onClick={() => void loadData()}
            loading={loading}
          >
            Refresh
          </Button>
          <Button leftSection={<KeyRound size={13} />} onClick={() => setPairingOpen(true)}>
            + Pairing Code
          </Button>
        </Group>
      </Group>

      <Group justify="space-between" align="center" wrap="wrap" gap="sm">
        <TextInput
          placeholder="Search name, device_net_id, owner, capability..."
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
            { label: 'Active', value: 'active' },
            { label: 'Archived', value: 'archived' },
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
              {statusFilter === 'active'
                ? 'No active nodes found. Generate a pairing code to enroll a device.'
                : 'No archived nodes found.'}
            </Text>
          </Box>
        ) : (
          <Table>
            <Table.Thead>
              <Table.Tr>
                <Table.Th>Name</Table.Th>
                <Table.Th>Status</Table.Th>
                <Table.Th>Owner</Table.Th>
                <Table.Th>Capabilities</Table.Th>
                <Table.Th>Linked Instance</Table.Th>
                <Table.Th>device_net_id</Table.Th>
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
                            Banned
                          </Badge>
                        )}
                        {paused && (
                          <Badge size="xs" color="yellow" variant="light">
                            Paused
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
                          {node.status === 'archived' ? 'archived' : node.presence || 'offline'}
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
        title={selectedNode ? selectedNode.displayName || 'Node Details' : 'Node Details'}
        size="lg"
      >
        {selectedNode && (
          <Stack gap="md">
            {activeBanRule && (
              <Alert color="red" variant="light" icon={<Ban size={16} />} title="Node Banned">
                Reason: {extractReason(activeBanRule) || 'Admin policy deny (* on *)'}
              </Alert>
            )}

            {activePauseRule && (
              <Alert
                color="yellow"
                variant="light"
                icon={<PauseCircle size={16} />}
                title="Remote Access Paused"
              >
                Incoming <Code>mesh:connect</Code> access is currently paused by owner policy.
              </Alert>
            )}

            {canEditSelectedNode && (
              <Paper withBorder p="sm" radius="sm" style={{ borderColor: '#e2e8f0' }}>
                <Stack gap="xs">
                  <Text size="xs" fw={600} c="#475569" tt="uppercase">
                    Display Name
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
                      Save Name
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
                  Share Access
                </Button>
                <Button
                  variant="default"
                  loading={actionBusy}
                  leftSection={
                    activePauseRule ? <PlayCircle size={13} /> : <PauseCircle size={13} />
                  }
                  onClick={() => void handleTogglePause()}
                >
                  {activePauseRule ? 'Resume Remote Access' : 'Pause Remote Access'}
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
                      Unban Node
                    </Button>
                  ) : (
                    <Button
                      variant="light"
                      color="red"
                      leftSection={<Ban size={13} />}
                      onClick={() => setBanOpen(true)}
                    >
                      Ban Node
                    </Button>
                  ))}
                <Button
                  variant="outline"
                  color="red"
                  leftSection={<Archive size={13} />}
                  onClick={confirmArchive}
                >
                  Archive Node
                </Button>
              </Group>
            )}

            <Divider color="#e2e8f0" />

            <Stack gap={6}>
              <Text size="xs" fw={600} c="#475569" tt="uppercase">
                Node Metadata
              </Text>
              <Table withRowBorders={false} verticalSpacing={4} horizontalSpacing={0}>
                <Table.Tbody>
                  <Table.Tr>
                    <Table.Td w={140} c="#64748b" fz="xs">
                      Node ID
                    </Table.Td>
                    <Table.Td>
                      <Code fz="xs">{selectedNode.id}</Code>
                    </Table.Td>
                  </Table.Tr>
                  <Table.Tr>
                    <Table.Td c="#64748b" fz="xs">
                      device_net_id
                    </Table.Td>
                    <Table.Td>
                      <Code fz="xs">{selectedNode.deviceNetId}</Code>
                    </Table.Td>
                  </Table.Tr>
                  <Table.Tr>
                    <Table.Td c="#64748b" fz="xs">
                      Status / Presence
                    </Table.Td>
                    <Table.Td>
                      <Group gap="xs">
                        <Badge
                          size="xs"
                          color={selectedNode.status === 'active' ? 'teal' : 'gray'}
                          variant="light"
                        >
                          {selectedNode.status}
                        </Badge>
                        <Badge
                          size="xs"
                          color={selectedNode.presence === 'online' ? 'teal' : 'gray'}
                          variant="outline"
                        >
                          {selectedNode.presence || 'offline'}
                        </Badge>
                      </Group>
                    </Table.Td>
                  </Table.Tr>
                  <Table.Tr>
                    <Table.Td c="#64748b" fz="xs">
                      Owner
                    </Table.Td>
                    <Table.Td fz="xs">
                      {formatOwner(selectedNode.ownerId)} (<Code fz="xs">{shortId(selectedNode.ownerId)}</Code>)
                    </Table.Td>
                  </Table.Tr>
                  <Table.Tr>
                    <Table.Td c="#64748b" fz="xs">
                      Boot ID
                    </Table.Td>
                    <Table.Td fz="xs">
                      {selectedNode.bootId ? <Code fz="xs">{selectedNode.bootId}</Code> : '-'}
                    </Table.Td>
                  </Table.Tr>
                  <Table.Tr>
                    <Table.Td c="#64748b" fz="xs">
                      Last Seen
                    </Table.Td>
                    <Table.Td fz="xs">
                      {selectedNode.lastSeenAt
                        ? `${formatRelativeTime(selectedNode.lastSeenAt)} (${formatDateTime(selectedNode.lastSeenAt)})`
                        : 'Never'}
                    </Table.Td>
                  </Table.Tr>
                  <Table.Tr>
                    <Table.Td c="#64748b" fz="xs">
                      Endpoints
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
                      Created
                    </Table.Td>
                    <Table.Td fz="xs">{formatDateTime(selectedNode.createdAt)}</Table.Td>
                  </Table.Tr>
                </Table.Tbody>
              </Table>
            </Stack>

            <Divider color="#e2e8f0" />

            <Stack gap={6}>
              <Text size="xs" fw={600} c="#475569" tt="uppercase">
                Linked Instance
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
                    Provider: {selectedLinkedInstance.provider} · Desired:{' '}
                    {selectedLinkedInstance.desiredState} · Epoch:{' '}
                    {selectedLinkedInstance.leaseEpoch}
                  </Text>
                </Paper>
              ) : (
                <Text size="xs" c="#64748b">
                  No compute instance is linked to this node.
                </Text>
              )}
            </Stack>

            <Divider color="#e2e8f0" />

            <Stack gap={6}>
              <Text size="xs" fw={600} c="#475569" tt="uppercase">
                Active Policy Rules ({drawerPolicies.length})
              </Text>
              {drawerLoading ? (
                <Loader size="xs" />
              ) : drawerPolicies.length === 0 ? (
                <Text size="xs" c="#64748b">
                  No explicit policy rules target this node. Owner has default allow; non-owners are
                  denied by default.
                </Text>
              ) : (
                <Stack gap="xs">
                  {drawerPolicies.map((rule) => {
                    const ruleReason = extractReason(rule);
                    const canModify =
                      isAdmin || (rule.source === 'owner' && rule.createdBy === user?.id);
                    const lockReason = !canModify
                      ? rule.source !== 'owner'
                        ? `Protected by higher source priority (${rule.source}). Only an admin can modify this rule.`
                        : 'You can only modify rules that you created.'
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
                              Subject:{' '}
                              {rule.subjectType === 'any'
                                ? 'Any (*)'
                                : formatOwner(rule.subjectId)}
                              {ruleReason ? ` · Reason: ${ruleReason}` : ''}
                            </Text>
                          </Stack>
                          <Group gap={4} wrap="nowrap">
                            <Tooltip label={canModify ? 'Edit rule' : lockReason}>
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
                            <Tooltip label={canModify ? 'Delete rule' : lockReason}>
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
              ? `Edit Policy Rule — ${selectedNode.displayName}`
              : `Share Access — ${selectedNode.displayName}`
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
        title={`Ban Node — ${selectedNode?.displayName ?? ''}`}
        size="sm"
      >
        <Stack gap="sm">
          <Alert color="red" variant="light" icon={<AlertCircle size={16} />}>
            Creates an <Code>admin</Code> deny rule on <Code>*:*</Code> for this node. Higher
            priority denies override all owner and external allow rules.
          </Alert>
          <TextInput
            label="Reason (stored in extra.reason)"
            placeholder="e.g. security_quarantine"
            value={banReason}
            onChange={(e) => setBanReason(e.currentTarget.value)}
          />
          <Group justify="flex-end" mt="xs">
            <Button variant="default" onClick={() => setBanOpen(false)}>
              Cancel
            </Button>
            <Button color="red" loading={actionBusy} onClick={() => void handleBanSubmit()}>
              Confirm Ban
            </Button>
          </Group>
        </Stack>
      </Modal>
    </Stack>
  );
}
