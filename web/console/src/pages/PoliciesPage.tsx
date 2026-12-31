import { useCallback, useEffect, useMemo, useState } from 'react';
import {
  ActionIcon,
  Badge,
  Box,
  Button,
  Code,
  Group,
  Loader,
  Select,
  Stack,
  Table,
  Text,
  Title,
  Tooltip,
} from '@mantine/core';
import { modals } from '@mantine/modals';
import { notifications } from '@mantine/notifications';
import { Pencil, Plus, RefreshCw, Trash2 } from 'lucide-react';
import { useTranslation } from 'react-i18next';
import { api } from '../api';
import { useAuth } from '../auth';
import { PolicyRuleModal } from '../components/PolicyRuleModal';
import type {
  DomainCapabilities,
  InstanceView,
  NodeView,
  PolicyRuleView,
  PolicySource,
  UserView,
} from '../types';
import { formatDateTime, getErrorMessage, shortId } from '../utils/format';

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

export function PoliciesPage() {
  const { t, i18n } = useTranslation();
  const { user } = useAuth();
  const isAdmin = user?.platformRole === 'admin';

  const [loading, setLoading] = useState(true);
  const [policies, setPolicies] = useState<PolicyRuleView[]>([]);
  const [capabilities, setCapabilities] = useState<DomainCapabilities[]>([]);
  const [users, setUsers] = useState<UserView[]>([]);
  const [nodes, setNodes] = useState<NodeView[]>([]);
  const [instances, setInstances] = useState<InstanceView[]>([]);

  const [domainFilter, setDomainFilter] = useState<string>('all');
  const [sourceFilter, setSourceFilter] = useState<string>('all');
  const [modalOpen, setModalOpen] = useState(false);
  const [editingRule, setEditingRule] = useState<PolicyRuleView | null>(null);

  const loadData = useCallback(async () => {
    setLoading(true);
    try {
      const [polRes, capsRes, usersRes, nodesRes, instRes] = await Promise.all([
        api.listPolicies({
          domain: domainFilter === 'all' ? undefined : domainFilter,
          source: sourceFilter === 'all' ? undefined : sourceFilter,
        }),
        api.listCapabilities(),
        isAdmin ? api.listUsers() : Promise.resolve([]),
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
        title: t('policies.toastLoadFailed'),
        message: getErrorMessage(err),
        color: 'red',
      });
    } finally {
      setLoading(false);
    }
  }, [domainFilter, sourceFilter, isAdmin, i18n.language, t]);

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

  const sourceBadge = (source: PolicySource): { label: string; color: string } => {
    switch (source) {
      case 'admin':
        return { label: t('policies.sourceAdminBadge'), color: 'dark' };
      case 'external':
        return { label: t('policies.sourceExternalBadge'), color: 'blue' };
      default:
        return { label: t('policies.sourceOwnerBadge'), color: 'gray' };
    }
  };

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

  const canModifyRule = (rule: PolicyRuleView): { allowed: boolean; reason?: string } => {
    if (isAdmin) return { allowed: true };
    if (rule.source !== 'owner') {
      return {
        allowed: false,
        reason: t('policies.protectedByPriority', { source: rule.source }),
      };
    }
    if (rule.createdBy && user && rule.createdBy !== user.id) {
      return {
        allowed: false,
        reason: t('policies.onlyOwnRules'),
      };
    }
    return { allowed: true };
  };

  const openCreateModal = () => {
    setEditingRule(null);
    setModalOpen(true);
  };

  const openEditModal = (rule: PolicyRuleView) => {
    setEditingRule(rule);
    setModalOpen(true);
  };

  const confirmDeleteRule = (rule: PolicyRuleView) => {
    modals.openConfirmModal({
      title: t('policies.deleteConfirmTitle'),
      children: (
        <Text size="sm" c="#334155">
          {t('policies.deleteConfirmBody', {
            effect: rule.effect.toUpperCase(),
            domain: rule.domain,
            action: rule.action,
          })}
        </Text>
      ),
      labels: { confirm: t('policies.deleteConfirmButton'), cancel: t('common.cancel') },
      confirmProps: { color: 'red' },
      onConfirm: async () => {
        try {
          await api.deletePolicy(rule.id);
          notifications.show({
            title: t('policies.toastDeleted'),
            message: t('policies.toastDeletedMsg', { domain: rule.domain, action: rule.action }),
            color: 'teal',
          });
          await loadData();
        } catch (err) {
          notifications.show({
            title: t('policies.toastDeleteFailed'),
            message: getErrorMessage(err),
            color: 'red',
          });
        }
      },
    });
  };

  const domainFilterOptions = useMemo(
    () => [
      { value: 'all', label: t('policies.allDomains') },
      ...capabilities.map((d) => ({ value: d.domain, label: d.domain })),
      { value: '*', label: t('policies.wildcardDomain') },
    ],
    [capabilities, t],
  );

  return (
    <Stack gap="md">
      <Group justify="space-between" align="center">
        <Title order={3} c="#0f172a">
          {t('policies.title')}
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
            {t('policies.addRule')}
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
            { value: 'all', label: t('policies.allSources') },
            { value: 'admin', label: t('policies.sourceAdmin') },
            { value: 'external', label: t('policies.sourceExternal') },
            { value: 'owner', label: t('policies.sourceOwner') },
          ]}
        />
        <Text size="xs" c="#64748b">
          {t('policies.count', { count: policies.length })}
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
              {t('policies.empty')}
            </Text>
          </Box>
        ) : (
          <Table>
            <Table.Thead>
              <Table.Tr>
                <Table.Th>{t('policies.colSource')}</Table.Th>
                <Table.Th>{t('policies.colDomain')}</Table.Th>
                <Table.Th>{t('policies.colSubject')}</Table.Th>
                <Table.Th>{t('policies.colResource')}</Table.Th>
                <Table.Th>{t('policies.colAction')}</Table.Th>
                <Table.Th>{t('policies.colEffect')}</Table.Th>
                <Table.Th>{t('policies.colConditions')}</Table.Th>
                <Table.Th>{t('policies.colExpires')}</Table.Th>
                <Table.Th w={84}>{t('common.actions')}</Table.Th>
              </Table.Tr>
            </Table.Thead>
            <Table.Tbody>
              {policies.map((rule) => {
                const sb = sourceBadge(rule.source);
                const perm = canModifyRule(rule);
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
                        {rule.expiresAt ? formatDateTime(rule.expiresAt) : t('common.never')}
                      </Text>
                    </Table.Td>
                    <Table.Td>
                      <Group gap={4} wrap="nowrap">
                        <Tooltip label={perm.allowed ? t('policies.editTooltip') : perm.reason}>
                          <span>
                            <ActionIcon
                              variant="subtle"
                              color="gray"
                              size="sm"
                              disabled={!perm.allowed}
                              onClick={() => openEditModal(rule)}
                            >
                              <Pencil size={13} />
                            </ActionIcon>
                          </span>
                        </Tooltip>
                        <Tooltip label={perm.allowed ? t('policies.deleteTooltip') : perm.reason}>
                          <span>
                            <ActionIcon
                              variant="subtle"
                              color="red"
                              size="sm"
                              disabled={!perm.allowed}
                              onClick={() => confirmDeleteRule(rule)}
                            >
                              <Trash2 size={13} />
                            </ActionIcon>
                          </span>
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

      <PolicyRuleModal
        opened={modalOpen}
        onClose={() => {
          setModalOpen(false);
          setEditingRule(null);
        }}
        onSaved={() => void loadData()}
        isAdmin={isAdmin}
        capabilities={capabilities}
        users={users}
        nodes={nodes}
        instances={instances}
        editingRule={editingRule}
      />
    </Stack>
  );
}
