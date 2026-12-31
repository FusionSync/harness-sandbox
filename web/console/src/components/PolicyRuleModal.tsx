import { useEffect, useMemo, useState } from 'react';
import {
  Alert,
  Button,
  Divider,
  Group,
  Modal,
  Select,
  Stack,
  Switch,
  Text,
  Textarea,
  TextInput,
} from '@mantine/core';
import { notifications } from '@mantine/notifications';
import { AlertCircle } from 'lucide-react';
import { useTranslation } from 'react-i18next';
import { api } from '../api';
import type {
  DomainCapabilities,
  InstanceView,
  NodeView,
  PolicyEffect,
  PolicyResourceType,
  PolicyRuleView,
  PolicySource,
  PolicySubjectType,
  UserView,
} from '../types';
import { getErrorMessage } from '../utils/format';

export interface PolicyRuleModalPrefill {
  source?: PolicySource;
  domain?: string;
  subjectType?: PolicySubjectType;
  subjectId?: string;
  resourceType?: PolicyResourceType;
  resourceId?: string;
  action?: string;
  effect?: PolicyEffect;
  lockResource?: boolean;
}

interface PolicyRuleModalProps {
  opened: boolean;
  onClose: () => void;
  onSaved: () => void;
  isAdmin: boolean;
  capabilities: DomainCapabilities[];
  users?: UserView[];
  nodes?: NodeView[];
  instances?: InstanceView[];
  prefill?: PolicyRuleModalPrefill;
  editingRule?: PolicyRuleView | null;
  title?: string;
}

function toDatetimeLocalValue(iso?: string): string {
  if (!iso) return '';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return '';
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

export function PolicyRuleModal({
  opened,
  onClose,
  onSaved,
  isAdmin,
  capabilities,
  users = [],
  nodes = [],
  instances = [],
  prefill,
  editingRule = null,
  title,
}: PolicyRuleModalProps) {
  const { t } = useTranslation();
  const isEditing = Boolean(editingRule);
  const modalTitle = title ?? (isEditing ? t('policies.modal.editTitle') : t('policies.modal.addTitle'));

  const [source, setSource] = useState<PolicySource>(isAdmin ? 'admin' : 'owner');
  const [domain, setDomain] = useState<string>('mesh');
  const [subjectType, setSubjectType] = useState<PolicySubjectType>('user');
  const [subjectId, setSubjectId] = useState<string>('');
  const [resourceType, setResourceType] = useState<PolicyResourceType>('node');
  const [resourceId, setResourceId] = useState<string>('');
  const [action, setAction] = useState<string>('connect');
  const [effect, setEffect] = useState<PolicyEffect>('allow');
  const [pathsInput, setPathsInput] = useState<string>('');
  const [readOnly, setReadOnly] = useState<boolean>(false);
  const [sessionId, setSessionId] = useState<string>('');
  const [expiresAtLocal, setExpiresAtLocal] = useState<string>('');
  const [reason, setReason] = useState<string>('');
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (!opened) return;
    setError(null);

    if (editingRule) {
      setSource(editingRule.source);
      setDomain(editingRule.domain);
      setSubjectType(editingRule.subjectType);
      setSubjectId(editingRule.subjectId);
      setResourceType(editingRule.resourceType);
      setResourceId(editingRule.resourceId);
      setAction(editingRule.action);
      setEffect(editingRule.effect);

      const cond = editingRule.conditions ?? {};
      const paths = Array.isArray(cond.paths)
        ? cond.paths.filter((p): p is string => typeof p === 'string').join('\n')
        : '';
      setPathsInput(paths);
      setReadOnly(cond.readonly === true);
      setSessionId(typeof cond.session_id === 'string' ? cond.session_id : '');
      setExpiresAtLocal(toDatetimeLocalValue(editingRule.expiresAt));
      const existingReason = editingRule.extra?.reason;
      setReason(typeof existingReason === 'string' ? existingReason : '');
      return;
    }

    setSource(prefill?.source ?? (isAdmin ? 'admin' : 'owner'));
    const nextDomain = prefill?.domain ?? capabilities[0]?.domain ?? 'mesh';
    setDomain(nextDomain);
    setSubjectType(prefill?.subjectType ?? 'user');
    setSubjectId(prefill?.subjectId ?? '');
    setResourceType(prefill?.resourceType ?? 'node');
    setResourceId(prefill?.resourceId ?? '');
    const domainDef = capabilities.find((d) => d.domain === nextDomain);
    setAction(prefill?.action ?? domainDef?.capabilities[0]?.action ?? '*');
    setEffect(prefill?.effect ?? 'allow');
    setPathsInput('');
    setReadOnly(false);
    setSessionId('');
    setExpiresAtLocal('');
    setReason('');
  }, [opened, editingRule, prefill, isAdmin, capabilities]);

  const domainOptions = useMemo(() => {
    const opts = capabilities.map((d) => ({
      value: d.domain,
      label: d.description ? `${d.domain} — ${d.description}` : d.domain,
    }));
    if (isAdmin) {
      opts.push({ value: '*', label: t('policies.modal.allDomainsOpt') });
    }
    if (domain && !opts.some((o) => o.value === domain)) {
      opts.push({ value: domain, label: domain });
    }
    return opts;
  }, [capabilities, isAdmin, domain, t]);

  const selectedDomainDef = useMemo(
    () => capabilities.find((d) => d.domain === domain),
    [capabilities, domain],
  );

  const actionOptions = useMemo(() => {
    if (!selectedDomainDef) {
      const fallback = [{ value: '*', label: t('policies.modal.allActionsOpt') }];
      if (action && action !== '*') {
        fallback.push({ value: action, label: action });
      }
      return fallback;
    }
    const opts = selectedDomainDef.capabilities.map((c) => {
      const desc = c.label && c.label !== c.action ? `${c.label} (${c.description || c.action})` : c.description;
      return {
        value: c.action,
        label: desc ? `${c.action} — ${desc}` : c.action,
      };
    });
    if (action && !opts.some((o) => o.value === action)) {
      opts.push({ value: action, label: action });
    }
    return opts;
  }, [selectedDomainDef, action, t]);

  const selectedCapabilityDef = useMemo(
    () => selectedDomainDef?.capabilities.find((c) => c.action === action),
    [selectedDomainDef, action],
  );

  const supportedConditions = selectedCapabilityDef?.conditions ?? [];

  const handleDomainChange = (val: string | null) => {
    if (!val) return;
    setDomain(val);
    const def = capabilities.find((d) => d.domain === val);
    setAction(def?.capabilities[0]?.action ?? '*');
  };

  const handleSubjectTypeChange = (val: string | null) => {
    if (val !== 'user' && val !== 'any') return;
    setSubjectType(val);
    if (val === 'any') {
      setSubjectId('*');
    } else if (subjectId === '*') {
      setSubjectId('');
    }
  };

  const handleResourceTypeChange = (val: string | null) => {
    if (val !== 'node' && val !== 'instance' && val !== '*') return;
    setResourceType(val);
    if (val === '*') {
      setResourceId('*');
    } else if (resourceId === '*') {
      setResourceId('');
    }
  };

  const userOptions = useMemo(() => {
    const opts = users.map((u) => ({
      value: u.id,
      label: `${u.displayName || u.username || u.authSubject} (${u.id.slice(0, 8)})`,
    }));
    if (subjectType === 'user' && subjectId && !opts.some((o) => o.value === subjectId)) {
      opts.push({ value: subjectId, label: subjectId });
    }
    return opts;
  }, [users, subjectType, subjectId]);

  const resourceOptions = useMemo(() => {
    if (resourceType === 'node') {
      const opts = nodes.map((n) => ({
        value: n.id,
        label: `${n.displayName || n.deviceNetId} (${n.id.slice(0, 8)})`,
      }));
      if (isAdmin && !prefill?.lockResource) {
        opts.unshift({ value: '*', label: t('policies.modal.anyNodeOpt') });
      }
      if (resourceId && !opts.some((o) => o.value === resourceId)) {
        opts.push({ value: resourceId, label: resourceId });
      }
      return opts;
    }
    if (resourceType === 'instance') {
      const opts = instances.map((i) => ({
        value: i.id,
        label: `${i.id.slice(0, 8)} (${i.provider} / ${i.phase})`,
      }));
      if (isAdmin && !prefill?.lockResource) {
        opts.unshift({ value: '*', label: t('policies.modal.anyInstanceOpt') });
      }
      if (resourceId && !opts.some((o) => o.value === resourceId)) {
        opts.push({ value: resourceId, label: resourceId });
      }
      return opts;
    }
    return [{ value: '*', label: t('policies.modal.allResourcesOpt') }];
  }, [resourceType, nodes, instances, isAdmin, prefill?.lockResource, resourceId, t]);

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    setError(null);

    const finalSubjectId = subjectType === 'any' ? '*' : subjectId.trim();
    const finalResourceId = resourceType === '*' ? '*' : resourceId.trim();

    if (!domain.trim() || !action.trim() || !finalSubjectId || !finalResourceId) {
      setError(t('policies.modal.validationRequired'));
      return;
    }

    const conditions: Record<string, unknown> = {};
    if (supportedConditions.includes('paths') && pathsInput.trim()) {
      const parsedPaths = pathsInput
        .split(/[\n,]/)
        .map((p) => p.trim())
        .filter(Boolean);
      if (parsedPaths.length > 0) {
        conditions.paths = parsedPaths;
      }
    }
    if (supportedConditions.includes('readonly') && readOnly) {
      conditions.readonly = true;
    }
    if (supportedConditions.includes('session_id') && sessionId.trim()) {
      conditions.session_id = sessionId.trim();
    }

    let expiresAt: string | null = null;
    if (expiresAtLocal.trim()) {
      const d = new Date(expiresAtLocal);
      if (Number.isNaN(d.getTime())) {
        setError(t('policies.modal.validationInvalidDate'));
        return;
      }
      expiresAt = d.toISOString();
    }

    const nextExtra: Record<string, unknown> = editingRule?.extra ? { ...editingRule.extra } : {};
    if (reason.trim()) {
      nextExtra.reason = reason.trim();
    } else {
      delete nextExtra.reason;
    }

    setSubmitting(true);
    try {
      if (editingRule) {
        await api.updatePolicy(editingRule.id, {
          source: isAdmin ? source : 'owner',
          domain: domain.trim(),
          subjectType,
          subjectId: finalSubjectId,
          resourceType,
          resourceId: finalResourceId,
          action: action.trim(),
          effect,
          conditions,
          expiresAt,
          extra: nextExtra,
        });
        notifications.show({
          title: t('policies.modal.toastUpdated'),
          message: t('policies.modal.toastUpdatedMsg', {
            effect: effect.toUpperCase(),
            domain,
            action,
          }),
          color: 'teal',
        });
      } else {
        await api.upsertPolicy({
          source: isAdmin ? source : 'owner',
          domain: domain.trim(),
          subjectType,
          subjectId: finalSubjectId,
          resourceType,
          resourceId: finalResourceId,
          action: action.trim(),
          effect,
          conditions: Object.keys(conditions).length > 0 ? conditions : undefined,
          expiresAt,
          extra: Object.keys(nextExtra).length > 0 ? nextExtra : undefined,
        });
        notifications.show({
          title: t('policies.modal.toastSaved'),
          message: t('policies.modal.toastSavedMsg', {
            effect: effect.toUpperCase(),
            domain,
            action,
          }),
          color: 'teal',
        });
      }
      onSaved();
      onClose();
    } catch (err) {
      setError(getErrorMessage(err));
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <Modal opened={opened} onClose={onClose} title={modalTitle} size="lg">
      <form onSubmit={handleSubmit}>
        <Stack gap="sm">
          {error && (
            <Alert color="red" variant="light" icon={<AlertCircle size={16} />}>
              {error}
            </Alert>
          )}

          <Group grow>
            <Select
              label={t('policies.modal.sourcePriority')}
              value={isAdmin ? source : 'owner'}
              onChange={(v) => v && setSource(v as PolicySource)}
              disabled={!isAdmin}
              data={[
                { value: 'admin', label: t('policies.modal.sourceAdminOpt') },
                { value: 'external', label: t('policies.modal.sourceExternalOpt') },
                { value: 'owner', label: t('policies.modal.sourceOwnerOpt') },
              ]}
            />
            <Select
              label={t('policies.modal.effect')}
              value={effect}
              onChange={(v) => v && setEffect(v as PolicyEffect)}
              data={[
                { value: 'allow', label: t('policies.modal.effectAllow') },
                { value: 'deny', label: t('policies.modal.effectDeny') },
              ]}
            />
          </Group>

          <Group grow>
            <Select
              label={t('policies.modal.domain')}
              value={domain}
              onChange={handleDomainChange}
              data={domainOptions}
              searchable
            />
            <Select
              label={t('policies.modal.action')}
              value={action}
              onChange={(v) => v && setAction(v)}
              data={actionOptions}
              searchable
            />
          </Group>

          <Group grow align="flex-end">
            <Select
              label={t('policies.modal.subjectType')}
              value={subjectType}
              onChange={handleSubjectTypeChange}
              data={[
                { value: 'user', label: t('policies.modal.subjectUserOpt') },
                { value: 'any', label: t('policies.modal.subjectAnyOpt') },
              ]}
            />
            {subjectType === 'any' ? (
              <TextInput label={t('policies.modal.subjectId')} value="*" disabled />
            ) : userOptions.length > 0 ? (
              <Select
                label={t('policies.modal.subjectUser')}
                placeholder={t('policies.modal.selectUser')}
                value={subjectId || null}
                onChange={(v) => setSubjectId(v ?? '')}
                data={userOptions}
                searchable
              />
            ) : (
              <TextInput
                label={t('policies.modal.subjectUuid')}
                placeholder={t('policies.modal.subjectUuid')}
                value={subjectId}
                onChange={(e) => setSubjectId(e.currentTarget.value)}
                required
              />
            )}
          </Group>

          <Group grow align="flex-end">
            <Select
              label={t('policies.modal.resourceType')}
              value={resourceType}
              onChange={handleResourceTypeChange}
              disabled={Boolean(prefill?.lockResource)}
              data={[
                { value: 'node', label: t('policies.modal.resourceNodeOpt') },
                { value: 'instance', label: t('policies.modal.resourceInstanceOpt') },
                ...(isAdmin ? [{ value: '*', label: t('policies.modal.resourceAllOpt') }] : []),
              ]}
            />
            {resourceType === '*' ? (
              <TextInput label={t('policies.modal.resourceId')} value="*" disabled />
            ) : resourceOptions.length > 0 ? (
              <Select
                label={t('policies.modal.resource')}
                placeholder={t('policies.modal.selectResource')}
                value={resourceId || null}
                onChange={(v) => setResourceId(v ?? '')}
                disabled={Boolean(prefill?.lockResource)}
                data={resourceOptions}
                searchable
              />
            ) : (
              <TextInput
                label={t('policies.modal.resourceUuid')}
                placeholder={t('policies.modal.resourceUuid')}
                value={resourceId}
                onChange={(e) => setResourceId(e.currentTarget.value)}
                disabled={Boolean(prefill?.lockResource)}
                required
              />
            )}
          </Group>

          {supportedConditions.length > 0 && (
            <>
              <Divider
                label={t('policies.modal.conditionsSection')}
                labelPosition="left"
                color="#e2e8f0"
              />
              {supportedConditions.includes('paths') && (
                <Textarea
                  label={t('policies.modal.allowedPaths')}
                  description={t('policies.modal.allowedPathsDesc')}
                  placeholder="/workspace/docs"
                  minRows={2}
                  value={pathsInput}
                  onChange={(e) => setPathsInput(e.currentTarget.value)}
                />
              )}
              <Group grow align="center">
                {supportedConditions.includes('session_id') && (
                  <TextInput
                    label={t('policies.modal.sessionId')}
                    placeholder={t('policies.modal.sessionIdPlaceholder')}
                    value={sessionId}
                    onChange={(e) => setSessionId(e.currentTarget.value)}
                  />
                )}
                {supportedConditions.includes('readonly') && (
                  <Switch
                    mt={supportedConditions.includes('session_id') ? 20 : 0}
                    label={t('policies.modal.readOnlySwitch')}
                    checked={readOnly}
                    onChange={(e) => setReadOnly(e.currentTarget.checked)}
                  />
                )}
              </Group>
            </>
          )}

          <Group grow align="flex-end">
            <Group gap="xs" align="flex-end" wrap="nowrap">
              <TextInput
                label={t('policies.modal.expiresAt')}
                type="datetime-local"
                style={{ flex: 1 }}
                value={expiresAtLocal}
                onChange={(e) => setExpiresAtLocal(e.currentTarget.value)}
              />
              {expiresAtLocal && (
                <Button variant="default" size="xs" mb={1} onClick={() => setExpiresAtLocal('')}>
                  {t('common.clear')}
                </Button>
              )}
            </Group>
            {effect === 'deny' && (
              <TextInput
                label={t('policies.modal.denyReason')}
                placeholder={t('policies.modal.denyReasonPlaceholder')}
                value={reason}
                onChange={(e) => setReason(e.currentTarget.value)}
              />
            )}
          </Group>

          <Text size="xs" c="#64748b">
            {isEditing ? t('policies.modal.editHint') : t('policies.modal.createHint')}
          </Text>

          <Group justify="flex-end" mt="xs">
            <Button variant="default" onClick={onClose}>
              {t('common.cancel')}
            </Button>
            <Button type="submit" loading={submitting}>
              {isEditing ? t('common.saveChanges') : t('policies.modal.saveRule')}
            </Button>
          </Group>
        </Stack>
      </form>
    </Modal>
  );
}
