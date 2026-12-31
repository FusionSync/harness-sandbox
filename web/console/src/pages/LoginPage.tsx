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
import { AlertCircle } from 'lucide-react';
import { useTranslation } from 'react-i18next';
import { api } from '../api';
import { useAuth } from '../auth';
import { LanguageToggle } from '../components/LanguageToggle';
import { getErrorMessage } from '../utils/format';

export function LoginPage() {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const { applyAuthResponse } = useAuth();
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const form = useForm({
    initialValues: {
      username: '',
      password: '',
    },
    validate: {
      username: (v) => (!v.trim() ? t('auth.validation.usernameRequired') : null),
      password: (v) => (!v ? t('auth.validation.passwordRequired') : null),
    },
  });

  const handleSubmit = form.onSubmit(async (values) => {
    setError(null);
    setSubmitting(true);
    try {
      const resp = await api.login({
        username: values.username.trim(),
        password: values.password,
      });
      applyAuthResponse(resp);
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
      <Box w="100%" maw={380}>
        <Paper withBorder p="xl" radius="md" bg="#ffffff" style={{ borderColor: '#e2e8f0' }}>
          <Stack gap="md">
            <div>
              <Title order={3} c="#0f172a">
                {t('app.name')}
              </Title>
              <Text size="xs" c="#64748b" mt={4}>
                {t('auth.loginSubtitle')}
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
                  placeholder={t('auth.usernamePlaceholder')}
                  required
                  autoComplete="username"
                  {...form.getInputProps('username')}
                />
                <PasswordInput
                  label={t('auth.password')}
                  placeholder={t('auth.passwordPlaceholder')}
                  required
                  autoComplete="current-password"
                  {...form.getInputProps('password')}
                />
                <Button type="submit" fullWidth size="sm" mt="xs" loading={submitting}>
                  {t('auth.signInButton')}
                </Button>
              </Stack>
            </form>
          </Stack>
        </Paper>
      </Box>
    </Center>
  );
}
