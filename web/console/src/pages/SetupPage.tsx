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
import { api } from '../api';
import { useAuth } from '../auth';
import { getErrorMessage } from '../utils/format';

export function SetupPage() {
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
      username: (v) => (v.trim().length < 2 ? 'Username must be at least 2 characters.' : null),
      password: (v) => (v.length < 6 ? 'Password must be at least 6 characters.' : null),
      confirmPassword: (v, values) => (v !== values.password ? 'Passwords do not match.' : null),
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
        title: 'Admin account created',
        message: `Signed in as ${resp.user.displayName || resp.user.username}.`,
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
    <Center mih="100vh" bg="#f8fafc" p="md">
      <Box w="100%" maw={400}>
        <Paper withBorder p="xl" radius="md" bg="#ffffff" style={{ borderColor: '#e2e8f0' }}>
          <Stack gap="md">
            <div>
              <Title order={3} c="#0f172a">
                Initial Setup
              </Title>
              <Text size="xs" c="#64748b" mt={4}>
                Create the initial local administrator account for this control plane.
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
                  label="Username"
                  placeholder="admin"
                  required
                  autoComplete="username"
                  {...form.getInputProps('username')}
                />
                <TextInput
                  label="Display Name"
                  placeholder="Administrator"
                  {...form.getInputProps('displayName')}
                />
                <PasswordInput
                  label="Password"
                  placeholder="Minimum 6 characters"
                  required
                  autoComplete="new-password"
                  {...form.getInputProps('password')}
                />
                <PasswordInput
                  label="Confirm Password"
                  placeholder="Re-enter password"
                  required
                  autoComplete="new-password"
                  {...form.getInputProps('confirmPassword')}
                />
                <Button type="submit" fullWidth size="sm" mt="xs" loading={submitting}>
                  Create Admin Account
                </Button>
              </Stack>
            </form>
          </Stack>
        </Paper>
      </Box>
    </Center>
  );
}
