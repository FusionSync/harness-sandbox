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
import { api } from '../api';
import { useAuth } from '../auth';
import { getErrorMessage } from '../utils/format';

export function LoginPage() {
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
      username: (v) => (!v.trim() ? 'Username is required.' : null),
      password: (v) => (!v ? 'Password is required.' : null),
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
    <Center mih="100vh" bg="#f8fafc" p="md">
      <Box w="100%" maw={380}>
        <Paper withBorder p="xl" radius="md" bg="#ffffff" style={{ borderColor: '#e2e8f0' }}>
          <Stack gap="md">
            <div>
              <Title order={3} c="#0f172a">
                Harness Control
              </Title>
              <Text size="xs" c="#64748b" mt={4}>
                Sign in with your local account credentials.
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
                  placeholder="Enter username"
                  required
                  autoComplete="username"
                  {...form.getInputProps('username')}
                />
                <PasswordInput
                  label="Password"
                  placeholder="Enter password"
                  required
                  autoComplete="current-password"
                  {...form.getInputProps('password')}
                />
                <Button type="submit" fullWidth size="sm" mt="xs" loading={submitting}>
                  Sign In
                </Button>
              </Stack>
            </form>
          </Stack>
        </Paper>
      </Box>
    </Center>
  );
}
