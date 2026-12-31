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
import { api } from '../api';
import type { CapabilityDefinition, DomainCapabilities } from '../types';
import { getErrorMessage } from '../utils/format';

interface NewCapRow {
  action: string;
  description: string;
  conditionsText: string;
}

export function CapabilitiesPage() {
  const [loading, setLoading] = useState(true);
  const [capabilities, setCapabilities] = useState<DomainCapabilities[]>([]);

  const [registerOpen, setRegisterOpen] = useState(false);
  const [newDomain, setNewDomain] = useState('');
  const [newDomainDesc, setNewDomainDesc] = useState('');
  const [newCapRows, setNewCapRows] = useState<NewCapRow[]>([
    { action: '', description: '', conditionsText: '' },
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
        title: 'Failed to load capabilities',
        message: getErrorMessage(err),
        color: 'red',
      });
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void loadCapabilities();
  }, [loadCapabilities]);

  const openRegisterModal = () => {
    setNewDomain('');
    setNewDomainDesc('');
    setNewCapRows([{ action: '', description: '', conditionsText: '' }]);
    setError(null);
    setRegisterOpen(true);
  };

  const handleRegister = async (e: React.FormEvent) => {
    e.preventDefault();
    setError(null);
    const domain = newDomain.trim();
    if (!domain) {
      setError('Domain name is required.');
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
      setError('Add at least one capability action.');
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
        title: 'Capabilities registered',
        message: `Registered ${defs.length} ${defs.length === 1 ? 'action' : 'actions'} under "${domain}".`,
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
          Capabilities
        </Title>
        <Group gap="xs">
          <Button
            variant="default"
            leftSection={<RefreshCw size={13} />}
            loading={loading}
            onClick={() => void loadCapabilities()}
          >
            Refresh
          </Button>
          <Button leftSection={<Plus size={13} />} onClick={openRegisterModal}>
            + Register Domain
          </Button>
        </Group>
      </Group>

      <Text size="xs" c="#64748b">
        {capabilities.length} registered permission{' '}
        {capabilities.length === 1 ? 'domain' : 'domains'}
      </Text>

      {loading && capabilities.length === 0 ? (
        <Group justify="center" py="xl">
          <Loader size="sm" />
        </Group>
      ) : capabilities.length === 0 ? (
        <Paper withBorder p="xl" radius="sm" ta="center" style={{ borderColor: '#e2e8f0' }}>
          <Text size="sm" c="#64748b">
            No policy capability domains registered.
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
                  {dom.capabilities.length} actions
                </Badge>
              </Group>

              <Box>
                <Table highlightOnHover={false}>
                  <Table.Thead>
                    <Table.Tr>
                      <Table.Th w={260}>Action</Table.Th>
                      <Table.Th>Description</Table.Th>
                      <Table.Th w={240}>Supported Conditions</Table.Th>
                    </Table.Tr>
                  </Table.Thead>
                  <Table.Tbody>
                    {dom.capabilities.map((cap) => (
                      <Table.Tr key={cap.action}>
                        <Table.Td>
                          <Code fz="xs">{cap.action}</Code>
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
        title="Register or Extend Domain Capabilities"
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
                label="Domain"
                placeholder="e.g. notebook"
                required
                value={newDomain}
                onChange={(e) => setNewDomain(e.currentTarget.value)}
              />
              <TextInput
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
                      prev.map((r, i) => (i === idx ? { ...r, action: e.currentTarget.value } : r)),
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
                  w={150}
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
                    { action: '', description: '', conditionsText: '' },
                  ])
                }
              >
                Add Action Row
              </Button>
              <Group gap="xs">
                <Button variant="default" onClick={() => setRegisterOpen(false)}>
                  Cancel
                </Button>
                <Button type="submit" loading={submitting}>
                  Register Capabilities
                </Button>
              </Group>
            </Group>
          </Stack>
        </form>
      </Modal>
    </Stack>
  );
}
