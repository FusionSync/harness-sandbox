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
  Paper,
  Select,
  Stack,
  Table,
  Text,
  TextInput,
  Title,
  Tooltip,
} from '@mantine/core';
import { modals } from '@mantine/modals';
import { notifications } from '@mantine/notifications';
import { AlertCircle, BookOpen, Plus, RefreshCw, Trash2 } from 'lucide-react';
import { api } from '../api';
import { PolicyRuleModal } from '../components/PolicyRuleModal';
import type {
  CapabilityDefinition,
  DomainCapabilities,
  InstanceView,
  NodeView,
  PolicyRuleView,
  PolicySource,
  UserView,
} from '../types';
import { formatDateTime, getErrorMessage, shortId } from '../utils/format';

function sourceBadge(source: PolicySource): { label: string; color: string } {
  switch (source) {
    case 'admin':
      return { label: 'admin 100', color: 'dark' };
    case 'external':
      return { label: 'external 50', color: 'blue' };
    default:
      return { label: 'owner 10', color: 'gray' };
  }
}

function summarizeConditions(rule: PolicyRuleView): string {
  const parts: string[] = [];
  if (rule.conditions && Object.keys(rule.conditions).length > 0) {
    const cond = rule.conditions;
    if (Array.isArray(cond.paths) && cond.paths.length > 0) {
      parts.push(`paths=${cond.paths.join(',')}`);
    }
    if (cond.readonly === true) {
      parts.push('readonly=true');
    }
    if (typeof cond.session_id === 'string' && cond.session_id) {
      parts.push(`session=${cond.session_id}`);
    }
    if (parts.length === 0) {
      parts.push(JSON.stringify(cond));
    }
  }
  const reason = rule.extra?.reason;
  if (typeof reason === 'string' && reason) {
    parts.push(`reason=${reason}`);
  }
  return parts.length > 0 ? parts.join(' · ') : '-';
}

interface NewCapRow {
  action: string;
  description: string;
  conditionsText: string;
}

export function PoliciesPage() {
  const [loading, setLoading] = useState(true);
  const [policies, setPolicies] = useState<PolicyRuleView[]>([]);
  const [capabilities, setCapabilities] = useState<DomainCapabilities[]>([]);
  const [users, setUsers] = useState<UserView[]>([]);
  const [nodes, setNodes] = useState<NodeView[]>([]);
  const [instances, setInstances] = useState<InstanceView[]>([]);

  const [domainFilter, setDomainFilter] = useState<string>('all');
  const [sourceFilter, setSourceFilter] = useState<string>('all');
  const [addRuleOpen, setAddRuleOpen] = useState(false);

  // Capabilities drawer
  const [capsOpen, setCapsOpen] = useState(false);
  const [newDomain, setNewDomain] = useState('');
  const [newDomainDesc, setNewDomainDesc] = useState('');
  const [newCapRows, setNewCapRows] = useState<NewCapRow[]>([
    { action: '', description: '', conditionsText: '' },
  ]);
  const [registeringCap, setRegisteringCap] = useState(false);
  const [capError, setCapError] = useState<string | null>(null);

  const loadData = useCallback(async () => {
    setLoading(true);
    try {
      const [polRes, capsRes, usersRes, nodesRes, instRes] = await Promise.all([
        api.listPolicies({
          domain: domainFilter === 'all' ? undefined : domainFilter,
          source: sourceFilter === 'all' ? undefined : sourceFilter,
        }),
        api.listCapabilities(),
        api.listUsers(),
        api.listNodes(),
        api.listInstances(),
      ]);
      setPolicies(polRes);
      setCapabilities(capsRes);
      setUsers(usersRes);
      setNodes(nodesRes);
      setInstances(instRes);
    } catch (err) {
      notifications.show({
        title: 'Failed to load policies',
        message: getErrorMessage(err),
        color: 'red',
      });
    } finally {
      setLoading(false);
    }
  }, [domainFilter, sourceFilter]);

  useEffect(() => {
    void loadData();
  }, [loadData]);

  const userNameMap = useMemo(() => {
    const map = new Map<string, string>();
    for (const u of users) map.set(u.id, u.displayName || u.username || u.authSubject);
    return map;
  }, [users]);

  const nodeNameMap = useMemo(() => {
    const map = new Map<string, string>();
    for (const n of nodes) map.set(n.id, n.displayName || n.deviceNetId);
    return map;
  }, [nodes]);

  const formatSubject = (rule: PolicyRuleView): string => {
    if (rule.subjectType === 'any' || rule.subjectId === '*') return 'any:*';
    return userNameMap.get(rule.subjectId) || shortId(rule.subjectId);
  };

  const formatResource = (rule: PolicyRuleView): string => {
    if (rule.resourceType === '*' && rule.resourceId === '*') return '*';
    if (rule.resourceId === '*') return `${rule.resourceType}:*`;
    if (rule.resourceType === 'node') {
      return `node:${nodeNameMap.get(rule.resourceId) || shortId(rule.resourceId)}`;
    }
    return `${rule.resourceType}:${shortId(rule.resourceId)}`;
  };

  const confirmDeleteRule = (rule: PolicyRuleView) => {
    modals.openConfirmModal({
      title: 'Delete Policy Rule',
      children: (
        <Text size="sm" c="#334155">
          Delete <Code>{rule.effect.toUpperCase()}</Code> rule on{' '}
          <Code>
            {rule.domain}:{rule.action}
          </Code>
          ?
        </Text>
      ),
      labels: { confirm: 'Delete Rule', cancel: 'Cancel' },
      confirmProps: { color: 'red' },
      onConfirm: async () => {
        try {
          await api.deletePolicy(rule.id);
          notifications.show({
            title: 'Policy rule deleted',
            message: `Removed ${rule.domain}:${rule.action}.`,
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

  const handleRegisterCapability = async (e: React.FormEvent) => {
    e.preventDefault();
    setCapError(null);
    const domain = newDomain.trim();
    if (!domain) {
      setCapError('Domain name is required.');
      return;
    }
    const defs: CapabilityDefinition[] = newCapRows
      .filter((r) => r.action.trim())
      .map((r) => {
        const conds = r.conditionsText
          .split(',')
          .map((c) => c.trim())
          .filter(Boolean);
        return {
          action: r.action.trim(),
          description: r.description.trim() || undefined,
          conditions: conds.length > 0 ? conds : undefined,
        };
      });
    if (defs.length === 0) {
      setCapError('Add at least one capability action.');
      return;
    }

    setRegisteringCap(true);
    try {
      await api.registerCapabilities({
        domain,
        description: newDomainDesc.trim() || undefined,
        capabilities: defs,
      });
      notifications.show({
        title: 'Capabilities registered',
        message: `Registered ${defs.length} capability ${defs.length === 1 ? 'action' : 'actions'} under "${domain}".`,
        color: 'teal',
      });
      setNewDomain('');
      setNewDomainDesc('');
      setNewCapRows([{ action: '', description: '', conditionsText: '' }]);
      await loadData();
    } catch (err) {
      setCapError(getErrorMessage(err));
    } finally {
      setRegisteringCap(false);
    }
  };

  const domainFilterOptions = useMemo(() => {
    const opts = [
      { value: 'all', label: 'All domains' },
      ...capabilities.map((d) => ({ value: d.domain, label: d.domain })),
      { value: '*', label: '* (wildcard)' },
    ];
    return opts;
  }, [capabilities]);

  return (
    <Stack gap="md">
      <Group justify="space-between" align="center">
        <Title order={3} c="#0f172a">
          Access Policies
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
          <Button
            variant="default"
            leftSection={<BookOpen size={13} />}
            onClick={() => setCapsOpen(true)}
          >
            Capabilities ({capabilities.length})
          </Button>
          <Button leftSection={<Plus size={13} />} onClick={() => setAddRuleOpen(true)}>
            + Add Rule
          </Button>
        </Group>
      </Group>

      <Group gap="sm" align="center">
        <Select
          size="xs"
          w={180}
          value={domainFilter}
          onChange={(v) => v && setDomainFilter(v)}
          data={domainFilterOptions}
        />
        <Select
          size="xs"
          w={180}
          value={sourceFilter}
          onChange={(v) => v && setSourceFilter(v)}
          data={[
            { value: 'all', label: 'All sources' },
            { value: 'admin', label: 'admin (100)' },
            { value: 'external', label: 'external (50)' },
            { value: 'owner', label: 'owner (10)' },
          ]}
        />
        <Text size="xs" c="#64748b">
          {policies.length} {policies.length === 1 ? 'rule' : 'rules'}
        </Text>
      </Group>

      <Box className="console-table-wrap">
        {loading && policies.length === 0 ? (
          <Group justify="center" py="xl">
            <Loader size="sm" />
          </Group>
        ) : policies.length === 0 ? (
          <Box py="xl" px="md" ta="center">
            <Text size="sm" c="#64748b">
              No policy rules found. Resource owners are allowed by default; non-owners require an
              explicit ALLOW rule.
            </Text>
          </Box>
        ) : (
          <Table>
            <Table.Thead>
              <Table.Tr>
                <Table.Th>Source</Table.Th>
                <Table.Th>Domain</Table.Th>
                <Table.Th>Subject</Table.Th>
                <Table.Th>Resource</Table.Th>
                <Table.Th>Action</Table.Th>
                <Table.Th>Effect</Table.Th>
                <Table.Th>Conditions</Table.Th>
                <Table.Th>Expires</Table.Th>
                <Table.Th w={52}></Table.Th>
              </Table.Tr>
            </Table.Thead>
            <Table.Tbody>
              {policies.map((rule) => {
                const sb = sourceBadge(rule.source);
                return (
                  <Table.Tr key={rule.id}>
                    <Table.Td>
                      <Badge size="xs" variant="light" color={sb.color}>
                        {sb.label}
                      </Badge>
                    </Table.Td>
                    <Table.Td>
                      <Code fz="xs">{rule.domain}</Code>
                    </Table.Td>
                    <Table.Td>
                      <Text size="xs" c="#0f172a">
                        {formatSubject(rule)}
                      </Text>
                    </Table.Td>
                    <Table.Td>
                      <Text size="xs" c="#334155">
                        {formatResource(rule)}
                      </Text>
                    </Table.Td>
                    <Table.Td>
                      <Code fz="xs">{rule.action}</Code>
                    </Table.Td>
                    <Table.Td>
                      <Badge
                        size="xs"
                        variant="light"
                        color={rule.effect === 'allow' ? 'teal' : 'red'}
                      >
                        {rule.effect.toUpperCase()}
                      </Badge>
                    </Table.Td>
                    <Table.Td>
                      <Text size="xs" c="#475569" maw={220} truncate>
                        {summarizeConditions(rule)}
                      </Text>
                    </Table.Td>
                    <Table.Td>
                      <Text size="xs" c="#64748b">
                        {rule.expiresAt ? formatDateTime(rule.expiresAt) : 'Never'}
                      </Text>
                    </Table.Td>
                    <Table.Td>
                      <Tooltip label="Delete rule">
                        <ActionIcon
                          variant="subtle"
                          color="red"
                          size="sm"
                          onClick={() => confirmDeleteRule(rule)}
                        >
                          <Trash2 size={13} />
                        </ActionIcon>
                      </Tooltip>
                    </Table.Td>
                  </Table.Tr>
                );
              })}
            </Table.Tbody>
          </Table>
        )}
      </Box>

      <PolicyRuleModal
        opened={addRuleOpen}
        onClose={() => setAddRuleOpen(false)}
        onSaved={() => void loadData()}
        isAdmin={true}
        capabilities={capabilities}
        users={users}
        nodes={nodes}
        instances={instances}
      />

      <Drawer
        opened={capsOpen}
        onClose={() => setCapsOpen(false)}
        title="Registered Policy Capabilities"
        size="lg"
      >
        <Stack gap="md">
          <Stack gap="xs">
            {capabilities.map((dom) => (
              <Paper
                key={dom.domain}
                withBorder
                p="sm"
                radius="sm"
                style={{ borderColor: '#e2e8f0' }}
              >
                <Group justify="space-between" mb={4}>
                  <Code fw={600} fz="xs">
                    {dom.domain}
                  </Code>
                  <Badge size="xs" variant="outline" color="gray">
                    {dom.capabilities.length} actions
                  </Badge>
                </Group>
                {dom.description && (
                  <Text size="xs" c="#64748b" mb="xs">
                    {dom.description}
                  </Text>
                )}
                <Stack gap={4}>
                  {dom.capabilities.map((c) => (
                    <Group key={c.action} justify="space-between" gap="xs" wrap="nowrap">
                      <Group gap={6} wrap="nowrap">
                        <Code fz="xs">{c.action}</Code>
                        {c.description && (
                          <Text size="xs" c="#475569">
                            {c.description}
                          </Text>
                        )}
                      </Group>
                      {c.conditions && c.conditions.length > 0 && (
                        <Group gap={4} wrap="nowrap">
                          {c.conditions.map((cond) => (
                            <Badge key={cond} size="xs" variant="light" color="gray">
                              {cond}
                            </Badge>
                          ))}
                        </Group>
                      )}
                    </Group>
                  ))}
                </Stack>
              </Paper>
            ))}
          </Stack>

          <Divider label="Register or Extend Domain" labelPosition="left" color="#e2e8f0" />

          <form onSubmit={handleRegisterCapability}>
            <Stack gap="xs">
              {capError && (
                <Alert color="red" variant="light" icon={<AlertCircle size={16} />}>
                  {capError}
                </Alert>
              )}

              <Group grow>
                <TextInput
                  size="xs"
                  label="Domain"
                  placeholder="e.g. notebook"
                  required
                  value={newDomain}
                  onChange={(e) => setNewDomain(e.currentTarget.value)}
                />
                <TextInput
                  size="xs"
                  label="Description"
                  placeholder="Optional summary"
                  value={newDomainDesc}
                  onChange={(e) => setNewDomainDesc(e.currentTarget.value)}
                />
              </Group>

              {newCapRows.map((row, idx) => (
                <Group key={idx} gap="xs" align="flex-end" wrap="nowrap">
                  <TextInput
                    size="xs"
                    label={idx === 0 ? 'Action' : undefined}
                    placeholder="kernel:execute"
                    value={row.action}
                    onChange={(e) =>
                      setNewCapRows((prev) =>
                        prev.map((r, i) =>
                          i === idx ? { ...r, action: e.currentTarget.value } : r,
                        ),
                      )
                    }
                    style={{ flex: 1 }}
                  />
                  <TextInput
                    size="xs"
                    label={idx === 0 ? 'Description' : undefined}
                    placeholder="Action description"
                    value={row.description}
                    onChange={(e) =>
                      setNewCapRows((prev) =>
                        prev.map((r, i) =>
                          i === idx ? { ...r, description: e.currentTarget.value } : r,
                        ),
                      )
                    }
                    style={{ flex: 1 }}
                  />
                  <TextInput
                    size="xs"
                    label={idx === 0 ? 'Conditions (csv)' : undefined}
                    placeholder="paths, readonly"
                    value={row.conditionsText}
                    onChange={(e) =>
                      setNewCapRows((prev) =>
                        prev.map((r, i) =>
                          i === idx ? { ...r, conditionsText: e.currentTarget.value } : r,
                        ),
                      )
                    }
                    w={140}
                  />
                  {newCapRows.length > 1 && (
                    <ActionIcon
                      variant="subtle"
                      color="red"
                      size="sm"
                      mb={2}
                      onClick={() => setNewCapRows((prev) => prev.filter((_, i) => i !== idx))}
                    >
                      <Trash2 size={13} />
                    </ActionIcon>
                  )}
                </Group>
              ))}

              <Group justify="space-between" mt={4}>
                <Button
                  variant="default"
                  size="xs"
                  leftSection={<Plus size={12} />}
                  onClick={() =>
                    setNewCapRows((prev) => [
                      ...prev,
                      { action: '', description: '', conditionsText: '' },
                    ])
                  }
                >
                  Add Action Row
                </Button>
                <Button type="submit" size="xs" loading={registeringCap}>
                  Register Capabilities
                </Button>
              </Group>
            </Stack>
          </form>
        </Stack>
      </Drawer>
    </Stack>
  );
}
