import { useCallback, useEffect, useState } from 'react';
import {
  ActionIcon,
  Alert,
  Badge,
  Box,
  Button,
  Code,
  Group,
  Loader,
  Modal,
  Paper,
  Stack,
  Table,
  Text,
  TextInput,
  Title,
} from '@mantine/core';
import { notifications } from '@mantine/notifications';
import { AlertCircle, Plus, RefreshCw, Trash2 } from 'lucide-react';
import { useTranslation } from 'react-i18next';
import { api } from '../api';
import type { CapabilityDefinition, DomainCapabilities } from '../types';
import { getErrorMessage } from '../utils/format';

interface NewCapRow {
  action: string;
  label: string;
  description: string;
  conditionsText: string;
}

export function CapabilitiesPage() {
  const { t, i18n } = useTranslation();
  const [loading, setLoading] = useState(true);
  const [capabilities, setCapabilities] = useState<DomainCapabilities[]>([]);

  const [registerOpen, setRegisterOpen] = useState(false);
  const [newDomain, setNewDomain] = useState('');
  const [newDomainDesc, setNewDomainDesc] = useState('');
  const [newCapRows, setNewCapRows] = useState<NewCapRow[]>([
    { action: '', label: '', description: '', conditionsText: '' },
  ]);
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const loadCapabilities = useCallback(async () => {
    setLoading(true);
    try {
      const list = await api.listCapabilities();
      setCapabilities(list);
    } catch (err) {
      notifications.show({
        title: t('capabilities.toastLoadFailed'),
        message: getErrorMessage(err),
        color: 'red',
      });
    } finally {
      setLoading(false);
    }
  }, [i18n.language, t]);

  useEffect(() => {
    void loadCapabilities();
  }, [loadCapabilities]);

  const openRegisterModal = () => {
    setNewDomain('');
    setNewDomainDesc('');
    setNewCapRows([{ action: '', label: '', description: '', conditionsText: '' }]);
    setError(null);
    setRegisterOpen(true);
  };

  const handleRegister = async (e: React.FormEvent) => {
    e.preventDefault();
    setError(null);
    const domain = newDomain.trim();
    if (!domain) {
      setError(t('capabilities.validationDomain'));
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
          label: r.label.trim() || undefined,
          description: r.description.trim() || undefined,
          conditions: conds.length > 0 ? conds : undefined,
        };
      });
    if (defs.length === 0) {
      setError(t('capabilities.validationAction'));
      return;
    }

    setSubmitting(true);
    try {
      await api.registerCapabilities({
        domain,
        description: newDomainDesc.trim() || undefined,
        capabilities: defs,
      });
      setRegisterOpen(false);
      notifications.show({
        title: t('capabilities.toastRegistered'),
        message: t('capabilities.toastRegisteredMsg', { count: defs.length, domain }),
        color: 'teal',
      });
      await loadCapabilities();
    } catch (err) {
      setError(getErrorMessage(err));
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <Stack gap="md">
      <Group justify="space-between" align="center">
        <Title order={3} c="#0f172a">
          {t('capabilities.title')}
        </Title>
        <Group gap="xs">
          <Button
            variant="default"
            leftSection={<RefreshCw size={13} />}
            loading={loading}
            onClick={() => void loadCapabilities()}
          >
            {t('common.refresh')}
          </Button>
          <Button leftSection={<Plus size={13} />} onClick={openRegisterModal}>
            {t('capabilities.registerDomain')}
          </Button>
        </Group>
      </Group>

      <Text size="xs" c="#64748b">
        {t('capabilities.count', { count: capabilities.length })}
      </Text>

      {loading && capabilities.length === 0 ? (
        <Group justify="center" py="xl">
          <Loader size="sm" />
        </Group>
      ) : capabilities.length === 0 ? (
        <Paper withBorder p="xl" radius="sm" ta="center" style={{ borderColor: '#e2e8f0' }}>
          <Text size="sm" c="#64748b">
            {t('capabilities.empty')}
          </Text>
        </Paper>
      ) : (
        <Stack gap="md">
          {capabilities.map((dom) => (
            <Paper
              key={dom.domain}
              withBorder
              radius="sm"
              style={{ borderColor: '#e2e8f0', overflow: 'hidden' }}
            >
              <Group
                justify="space-between"
                px="md"
                py="xs"
                bg="#f8fafc"
                style={{ borderBottom: '1px solid #e2e8f0' }}
              >
                <Group gap="sm">
                  <Code fw={600} fz="xs">
                    {dom.domain}
                  </Code>
                  {dom.description && (
                    <Text size="xs" c="#475569">
                      {dom.description}
                    </Text>
                  )}
                </Group>
                <Badge size="xs" variant="outline" color="gray">
                  {t('capabilities.actionsCount', { count: dom.capabilities.length })}
                </Badge>
              </Group>

              <Box>
                <Table highlightOnHover={false}>
                  <Table.Thead>
                    <Table.Tr>
                      <Table.Th w={230}>{t('capabilities.colAction')}</Table.Th>
                      <Table.Th w={180}>{t('capabilities.colLabel')}</Table.Th>
                      <Table.Th>{t('capabilities.colDescription')}</Table.Th>
                      <Table.Th w={220}>{t('capabilities.colConditions')}</Table.Th>
                    </Table.Tr>
                  </Table.Thead>
                  <Table.Tbody>
                    {dom.capabilities.map((cap) => (
                      <Table.Tr key={cap.action}>
                        <Table.Td>
                          <Code fz="xs">{cap.action}</Code>
                        </Table.Td>
                        <Table.Td>
                          <Text size="xs" fw={500} c="#0f172a">
                            {cap.label || cap.action}
                          </Text>
                        </Table.Td>
                        <Table.Td>
                          <Text size="xs" c="#334155">
                            {cap.description || '-'}
                          </Text>
                        </Table.Td>
                        <Table.Td>
                          {cap.conditions && cap.conditions.length > 0 ? (
                            <Group gap={4} wrap="wrap">
                              {cap.conditions.map((cond) => (
                                <Badge key={cond} size="xs" variant="light" color="gray">
                                  {cond}
                                </Badge>
                              ))}
                            </Group>
                          ) : (
                            <Text size="xs" c="#94a3b8">
                              -
                            </Text>
                          )}
                        </Table.Td>
                      </Table.Tr>
                    ))}
                  </Table.Tbody>
                </Table>
              </Box>
            </Paper>
          ))}
        </Stack>
      )}

      <Modal
        opened={registerOpen}
        onClose={() => setRegisterOpen(false)}
        title={t('capabilities.modalTitle')}
        size="lg"
      >
        <form onSubmit={handleRegister}>
          <Stack gap="sm">
            {error && (
              <Alert color="red" variant="light" icon={<AlertCircle size={16} />}>
                {error}
              </Alert>
            )}

            <Group grow>
              <TextInput
                label={t('capabilities.fieldDomain')}
                placeholder={t('capabilities.fieldDomainPlaceholder')}
                required
                value={newDomain}
                onChange={(e) => setNewDomain(e.currentTarget.value)}
              />
              <TextInput
                label={t('capabilities.fieldDescription')}
                placeholder={t('capabilities.fieldDescriptionPlaceholder')}
                value={newDomainDesc}
                onChange={(e) => setNewDomainDesc(e.currentTarget.value)}
              />
            </Group>

            {newCapRows.map((row, idx) => (
              <Group key={idx} gap="xs" align="flex-end" wrap="nowrap">
                <TextInput
                  size="xs"
                  label={idx === 0 ? t('capabilities.fieldAction') : undefined}
                  placeholder={t('capabilities.fieldActionPlaceholder')}
                  value={row.action}
                  onChange={(e) =>
                    setNewCapRows((prev) =>
                      prev.map((r, i) => (i === idx ? { ...r, action: e.currentTarget.value } : r)),
                    )
                  }
                  style={{ flex: 1 }}
                />
                <TextInput
                  size="xs"
                  label={idx === 0 ? t('capabilities.fieldLabel') : undefined}
                  placeholder={t('capabilities.fieldLabelPlaceholder')}
                  value={row.label}
                  onChange={(e) =>
                    setNewCapRows((prev) =>
                      prev.map((r, i) => (i === idx ? { ...r, label: e.currentTarget.value } : r)),
                    )
                  }
                  w={130}
                />
                <TextInput
                  size="xs"
                  label={idx === 0 ? t('capabilities.fieldActionDesc') : undefined}
                  placeholder={t('capabilities.fieldActionDescPlaceholder')}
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
                  label={idx === 0 ? t('capabilities.fieldConditions') : undefined}
                  placeholder={t('capabilities.fieldConditionsPlaceholder')}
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

            <Group justify="space-between" mt="xs">
              <Button
                variant="default"
                size="xs"
                leftSection={<Plus size={12} />}
                onClick={() =>
                  setNewCapRows((prev) => [
                    ...prev,
                    { action: '', label: '', description: '', conditionsText: '' },
                  ])
                }
              >
                {t('capabilities.addActionRow')}
              </Button>
              <Group gap="xs">
                <Button variant="default" onClick={() => setRegisterOpen(false)}>
                  {t('common.cancel')}
                </Button>
                <Button type="submit" loading={submitting}>
                  {t('capabilities.submitRegister')}
                </Button>
              </Group>
            </Group>
          </Stack>
        </form>
      </Modal>
    </Stack>
  );
}
