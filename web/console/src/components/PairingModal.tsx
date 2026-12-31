import { useCallback, useEffect, useState } from 'react';
import {
  ActionIcon,
  Alert,
  Button,
  Code,
  CopyButton,
  Group,
  Modal,
  Paper,
  Stack,
  Text,
  Tooltip,
} from '@mantine/core';
import { AlertCircle, Check, Copy, RefreshCw } from 'lucide-react';
import { useTranslation } from 'react-i18next';
import { api } from '../api';
import type { PairingCodeResponse } from '../types';
import { formatDateTime, getErrorMessage } from '../utils/format';

interface PairingModalProps {
  opened: boolean;
  onClose: () => void;
}

export function PairingModal({ opened, onClose }: PairingModalProps) {
  const { t } = useTranslation();
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [pairing, setPairing] = useState<PairingCodeResponse | null>(null);

  const generateCode = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      const resp = await api.startPairing(300);
      setPairing(resp);
    } catch (err) {
      setError(getErrorMessage(err));
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    if (opened) {
      void generateCode();
    } else {
      setPairing(null);
      setError(null);
    }
  }, [opened, generateCode]);

  return (
    <Modal opened={opened} onClose={onClose} title={t('pairing.title')} size="sm">
      <Stack gap="md">
        <Text size="xs" c="#475569">
          {t('pairing.description')}
        </Text>

        {error && (
          <Alert color="red" variant="light" icon={<AlertCircle size={16} />}>
            {error}
          </Alert>
        )}

        {pairing && (
          <Paper
            withBorder
            p="md"
            radius="sm"
            bg="#f8fafc"
            style={{ borderColor: '#e2e8f0' }}
          >
            <Group justify="space-between" align="center">
              <Code
                fz="xl"
                fw={700}
                bg="transparent"
                c="#0f172a"
                style={{ letterSpacing: '0.1em', padding: 0 }}
              >
                {pairing.code}
              </Code>
              <CopyButton value={pairing.code}>
                {({ copied, copy }) => (
                  <Tooltip label={copied ? t('common.copied') : t('pairing.copyTooltip')}>
                    <ActionIcon variant="default" size="md" onClick={copy}>
                      {copied ? <Check size={14} /> : <Copy size={14} />}
                    </ActionIcon>
                  </Tooltip>
                )}
              </CopyButton>
            </Group>
            <Text size="xs" c="#64748b" mt="xs">
              {t('pairing.expiresAt', { time: formatDateTime(pairing.expiresAt) })}
            </Text>
          </Paper>
        )}

        <Group justify="space-between">
          <Button
            variant="default"
            leftSection={<RefreshCw size={13} />}
            loading={loading}
            onClick={() => void generateCode()}
          >
            {t('pairing.generateNew')}
          </Button>
          <Button onClick={onClose}>{t('common.done')}</Button>
        </Group>
      </Stack>
    </Modal>
  );
}
