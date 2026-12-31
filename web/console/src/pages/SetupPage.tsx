import { useState } from 'react';
import { useNavigate } from 'react-router-dom';
import {
  Alert,
  Box,
  Button,
  Center,
  Paper,
  PasswordInput,
  Stack,
  Text,
  TextInput,
  Title,
} from '@mantine/core';
import { useForm } from '@mantine/form';
import { notifications } from '@mantine/notifications';
import { AlertCircle } from 'lucide-react';
import { useTranslation } from 'react-i18next';
import { api } from '../api';
import { useAuth } from '../auth';
import { LanguageToggle } from '../components/LanguageToggle';
import { getErrorMessage } from '../utils/format';

export function SetupPage() {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const { applyAuthResponse } = useAuth();
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const form = useForm({
    initialValues: {
      username: 'admin',
      displayName: 'Administrator',
      password: '',
      confirmPassword: '',
    },
    validate: {
      username: (v) => (v.trim().length < 2 ? t('auth.validation.usernameMin') : null),
      password: (v) => (v.length < 6 ? t('auth.validation.passwordMin') : null),
      confirmPassword: (v, values) =>
        v !== values.password ? t('auth.validation.passwordMismatch') : null,
    },
  });

  const handleSubmit = form.onSubmit(async (values) => {
    setError(null);
    setSubmitting(true);
    try {
      const resp = await api.setupAdmin({
        username: values.username.trim(),
        displayName: values.displayName.trim() || values.username.trim(),
        password: values.password,
      });
      applyAuthResponse(resp);
      notifications.show({
        title: t('auth.adminCreatedTitle'),
        message: t('auth.adminCreatedMessage', {
          name: resp.user.displayName || resp.user.username,
        }),
        color: 'teal',
      });
      navigate('/nodes', { replace: true });
    } catch (err) {
      setError(getErrorMessage(err));
    } finally {
      setSubmitting(false);
    }
  });

  return (
    <Center mih="100vh" bg="#f8fafc" p="md" pos="relative">
      <Box pos="absolute" top={16} right={16}>
        <LanguageToggle />
      </Box>
      <Box w="100%" maw={400}>
        <Paper withBorder p="xl" radius="md" bg="#ffffff" style={{ borderColor: '#e2e8f0' }}>
          <Stack gap="md">
            <div>
              <Title order={3} c="#0f172a">
                {t('auth.setupTitle')}
              </Title>
              <Text size="xs" c="#64748b" mt={4}>
                {t('auth.setupSubtitle')}
              </Text>
            </div>

            {error && (
              <Alert color="red" variant="light" icon={<AlertCircle size={16} />}>
                {error}
              </Alert>
            )}

            <form onSubmit={handleSubmit}>
              <Stack gap="sm">
                <TextInput
                  label={t('auth.username')}
                  placeholder="admin"
                  required
                  autoComplete="username"
                  {...form.getInputProps('username')}
                />
                <TextInput
                  label={t('auth.displayName')}
                  placeholder={t('auth.displayNamePlaceholder')}
                  {...form.getInputProps('displayName')}
                />
                <PasswordInput
                  label={t('auth.password')}
                  placeholder={t('auth.passwordMinPlaceholder')}
                  required
                  autoComplete="new-password"
                  {...form.getInputProps('password')}
                />
                <PasswordInput
                  label={t('auth.confirmPassword')}
                  placeholder={t('auth.confirmPasswordPlaceholder')}
                  required
                  autoComplete="new-password"
                  {...form.getInputProps('confirmPassword')}
                />
                <Button type="submit" fullWidth size="sm" mt="xs" loading={submitting}>
                  {t('auth.createAdminButton')}
                </Button>
              </Stack>
            </form>
          </Stack>
        </Paper>
      </Box>
    </Center>
  );
}
