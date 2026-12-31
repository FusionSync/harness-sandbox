import { useCallback, useEffect, useState } from 'react';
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
import { AlertCircle, Pencil, Plus, RefreshCw, Trash2 } from 'lucide-react';
import { useTranslation } from 'react-i18next';
import { api } from '../api';
import type { RelayAuthConfig, RelayKind, RelayView } from '../types';
import { getErrorMessage } from '../utils/format';

function kindBadgeColor(kind: string): string {
  switch (kind) {
    case 'stun':
      return 'teal';
    case 'turn':
      return 'blue';
    default:
      return 'gray';
  }
}

export function RelaysPage() {
  const { t } = useTranslation();
  const [loading, setLoading] = useState(true);
  const [relays, setRelays] = useState<RelayView[]>([]);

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

  const loadRelays = useCallback(async () => {
    setLoading(true);
    try {
      const list = await api.listRelays();
      setRelays(list);
    } catch (err) {
      notifications.show({
        title: t('relays.toastLoadFailed'),
        message: getErrorMessage(err),
        color: 'red',
      });
    } finally {
      setLoading(false);
    }
  }, [t]);

  useEffect(() => {
    void loadRelays();
  }, [loadRelays]);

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
      setRelayError(t('relays.validationRequired'));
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
          title: t('relays.toastUpdated'),
          message: t('relays.toastUpdatedMsg', { name: relayName.trim() }),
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
          title: t('relays.toastCreated'),
          message: t('relays.toastCreatedMsg', { name: relayName.trim() }),
          color: 'teal',
        });
      }
      setRelayModalOpen(false);
      await loadRelays();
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
        title: t('relays.toastUpdateFailed'),
        message: getErrorMessage(err),
        color: 'red',
      });
    }
  };

  const confirmDeleteRelay = (relay: RelayView) => {
    modals.openConfirmModal({
      title: t('relays.deleteConfirmTitle'),
      children: (
        <Text size="sm" c="#334155">
          {t('relays.deleteConfirmBody', { name: relay.name, endpoint: relay.endpoint })}
        </Text>
      ),
      labels: { confirm: t('common.delete'), cancel: t('common.cancel') },
      confirmProps: { color: 'red' },
      onConfirm: async () => {
        try {
          await api.deleteRelay(relay.id);
          notifications.show({
            title: t('relays.toastDeleted'),
            message: t('relays.toastDeletedMsg', { name: relay.name }),
            color: 'teal',
          });
          await loadRelays();
        } catch (err) {
          notifications.show({
            title: t('relays.toastDeleteFailed'),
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
          {t('relays.title')}
        </Title>
        <Group gap="xs">
          <Button
            variant="default"
            leftSection={<RefreshCw size={13} />}
            loading={loading}
            onClick={() => void loadRelays()}
          >
            {t('common.refresh')}
          </Button>
          <Button leftSection={<Plus size={13} />} onClick={openCreateRelay}>
            {t('relays.addRelay')}
          </Button>
        </Group>
      </Group>

      <Text size="xs" c="#64748b">
        {t('relays.count', { count: relays.length })}
      </Text>

      <Box className="console-table-wrap">
        {loading && relays.length === 0 ? (
          <Group justify="center" py="xl">
            <Loader size="sm" />
          </Group>
        ) : relays.length === 0 ? (
          <Box py="xl" px="md" ta="center">
            <Text size="sm" c="#64748b">
              {t('relays.empty')}
            </Text>
          </Box>
        ) : (
          <Table>
            <Table.Thead>
              <Table.Tr>
                <Table.Th>{t('relays.colName')}</Table.Th>
                <Table.Th>{t('relays.colKind')}</Table.Th>
                <Table.Th>{t('relays.colEndpoint')}</Table.Th>
                <Table.Th>{t('relays.colRegion')}</Table.Th>
                <Table.Th>{t('relays.colWeight')}</Table.Th>
                <Table.Th>{t('relays.colAuth')}</Table.Th>
                <Table.Th>{t('relays.colEnabled')}</Table.Th>
                <Table.Th w={88}>{t('common.actions')}</Table.Th>
              </Table.Tr>
            </Table.Thead>
            <Table.Tbody>
              {relays.map((relay) => (
                <Table.Tr key={relay.id}>
                  <Table.Td fw={500}>{relay.name}</Table.Td>
                  <Table.Td>
                    <Badge size="xs" variant="light" color={kindBadgeColor(relay.kind)}>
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
                      {relay.hasAuthConfig ? t('relays.authEncrypted') : t('relays.authNone')}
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
                      <Tooltip label={t('relays.editTooltip')}>
                        <ActionIcon
                          variant="subtle"
                          color="gray"
                          size="sm"
                          onClick={() => openEditRelay(relay)}
                        >
                          <Pencil size={13} />
                        </ActionIcon>
                      </Tooltip>
                      <Tooltip label={t('relays.deleteTooltip')}>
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

      <Modal
        opened={relayModalOpen}
        onClose={() => setRelayModalOpen(false)}
        title={
          editingRelay
            ? t('relays.editModalTitle', { name: editingRelay.name })
            : t('relays.createModalTitle')
        }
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
                label={t('relays.fieldName')}
                placeholder={t('relays.fieldNamePlaceholder')}
                required
                value={relayName}
                onChange={(e) => setRelayName(e.currentTarget.value)}
              />
              <Select
                label={t('relays.fieldKind')}
                value={relayKind}
                onChange={(v) => v && setRelayKind(v as RelayKind)}
                data={[
                  { value: 'stun', label: t('relays.kindStun') },
                  { value: 'turn', label: t('relays.kindTurn') },
                  { value: 'relay', label: t('relays.kindRelay') },
                ]}
              />
            </Group>

            <TextInput
              label={t('relays.fieldEndpoint')}
              placeholder={t('relays.fieldEndpointPlaceholder')}
              required
              value={relayEndpoint}
              onChange={(e) => setRelayEndpoint(e.currentTarget.value)}
            />

            <Group grow align="flex-end">
              <TextInput
                label={t('relays.fieldRegion')}
                placeholder={t('relays.fieldRegionPlaceholder')}
                value={relayRegion}
                onChange={(e) => setRelayRegion(e.currentTarget.value)}
              />
              <NumberInput
                label={t('relays.fieldWeight')}
                min={0}
                value={relayWeight}
                onChange={(v) => setRelayWeight(typeof v === 'number' ? v : 100)}
              />
            </Group>

            <Switch
              label={t('common.enabled')}
              checked={relayEnabled}
              onChange={(e) => setRelayEnabled(e.currentTarget.checked)}
            />

            <Divider
              label={
                editingRelay?.hasAuthConfig
                  ? t('relays.authSectionReplace')
                  : t('relays.authSectionOptional')
              }
              labelPosition="left"
              color="#e2e8f0"
            />

            <PasswordInput
              label={t('relays.fieldSharedSecret')}
              placeholder={t('relays.fieldSharedSecretPlaceholder')}
              value={sharedSecret}
              onChange={(e) => setSharedSecret(e.currentTarget.value)}
            />
            <Group grow>
              <TextInput
                label={t('relays.fieldStaticUsername')}
                placeholder={t('relays.optionalPlaceholder')}
                value={authUsername}
                onChange={(e) => setAuthUsername(e.currentTarget.value)}
              />
              <PasswordInput
                label={t('relays.fieldStaticCredential')}
                placeholder={t('relays.optionalPlaceholder')}
                value={authCredential}
                onChange={(e) => setAuthCredential(e.currentTarget.value)}
              />
            </Group>

            <Group justify="flex-end" mt="xs">
              <Button variant="default" onClick={() => setRelayModalOpen(false)}>
                {t('common.cancel')}
              </Button>
              <Button type="submit" loading={savingRelay}>
                {editingRelay ? t('common.saveChanges') : t('relays.createButton')}
              </Button>
            </Group>
          </Stack>
        </form>
      </Modal>
    </Stack>
  );
}
