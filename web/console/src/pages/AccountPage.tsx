import { useEffect, useState } from 'react';
import {
  Alert,
  Badge,
  Button,
  Code,
  Group,
  Paper,
  PasswordInput,
  Stack,
  Text,
  TextInput,
  Title,
} from '@mantine/core';
import { notifications } from '@mantine/notifications';
import { AlertCircle, Info } from 'lucide-react';
import { api } from '../api';
import { useAuth } from '../auth';
import { getErrorMessage } from '../utils/format';

export function AccountPage() {
  const { user, updateCurrentUser } = useAuth();

  const [displayName, setDisplayName] = useState(user?.displayName ?? '');
  const [savingProfile, setSavingProfile] = useState(false);
  const [profileError, setProfileError] = useState<string | null>(null);

  const [oldPassword, setOldPassword] = useState('');
  const [newPassword, setNewPassword] = useState('');
  const [confirmPassword, setConfirmPassword] = useState('');
  const [savingPassword, setSavingPassword] = useState(false);
  const [passwordError, setPasswordError] = useState<string | null>(null);

  useEffect(() => {
    setDisplayName(user?.displayName ?? '');
  }, [user?.displayName]);

  if (!user) return null;

  const isLocal = user.authProvider === 'local';

  const handleSaveProfile = async (e: React.FormEvent) => {
    e.preventDefault();
    setProfileError(null);
    const trimmed = displayName.trim();
    if (!trimmed) {
      setProfileError('Display name cannot be empty.');
      return;
    }
    setSavingProfile(true);
    try {
      const updated = await api.updateUser(user.id, { displayName: trimmed });
      updateCurrentUser(updated);
      notifications.show({
        title: 'Profile updated',
        message: `Display name saved as "${updated.displayName}".`,
        color: 'teal',
      });
    } catch (err) {
      setProfileError(getErrorMessage(err));
    } finally {
      setSavingProfile(false);
    }
  };

  const handleChangePassword = async (e: React.FormEvent) => {
    e.preventDefault();
    setPasswordError(null);
    if (!oldPassword) {
      setPasswordError('Current password is required.');
      return;
    }
    if (newPassword.length < 6) {
      setPasswordError('New password must be at least 6 characters.');
      return;
    }
    if (newPassword !== confirmPassword) {
      setPasswordError('New passwords do not match.');
      return;
    }
    setSavingPassword(true);
    try {
      await api.changePassword({ oldPassword, newPassword });
      setOldPassword('');
      setNewPassword('');
      setConfirmPassword('');
      notifications.show({
        title: 'Password updated',
        message: 'Your local password has been changed.',
        color: 'teal',
      });
    } catch (err) {
      setPasswordError(getErrorMessage(err));
    } finally {
      setSavingPassword(false);
    }
  };

  return (
    <Stack gap="md" maw={560}>
      <Title order={3} c="#0f172a">
        Account
      </Title>

      <Paper withBorder p="md" radius="sm" style={{ borderColor: '#e2e8f0' }}>
        <form onSubmit={handleSaveProfile}>
          <Stack gap="sm">
            <Group justify="space-between" align="center">
              <Text size="sm" fw={600} c="#0f172a">
                Profile
              </Text>
              <Group gap={6}>
                <Badge size="xs" variant="outline" color="gray">
                  {user.authProvider}
                </Badge>
                <Badge size="xs" variant="light" color="gray">
                  {user.platformRole}
                </Badge>
              </Group>
            </Group>

            {profileError && (
              <Alert color="red" variant="light" icon={<AlertCircle size={16} />}>
                {profileError}
              </Alert>
            )}

            <Group gap="xs">
              <Text size="xs" c="#64748b">
                Account ID:
              </Text>
              <Code fz="xs">{user.id}</Code>
            </Group>

            <TextInput
              label="Username"
              value={user.username || user.authSubject}
              disabled
            />

            <TextInput
              label="Display Name"
              value={displayName}
              onChange={(e) => setDisplayName(e.currentTarget.value)}
              required
            />

            <Group justify="flex-end">
              <Button
                type="submit"
                loading={savingProfile}
                disabled={!displayName.trim() || displayName.trim() === user.displayName}
              >
                Save Display Name
              </Button>
            </Group>
          </Stack>
        </form>
      </Paper>

      <Paper withBorder p="md" radius="sm" style={{ borderColor: '#e2e8f0' }}>
        <Stack gap="sm">
          <Text size="sm" fw={600} c="#0f172a">
            Password
          </Text>

          {!isLocal ? (
            <Alert color="blue" variant="light" icon={<Info size={16} />}>
              This account authenticates via <Code>{user.authProvider}</Code>. Manage your password
              through your external identity provider.
            </Alert>
          ) : (
            <form onSubmit={handleChangePassword}>
              <Stack gap="sm">
                {passwordError && (
                  <Alert color="red" variant="light" icon={<AlertCircle size={16} />}>
                    {passwordError}
                  </Alert>
                )}

                <PasswordInput
                  label="Current Password"
                  autoComplete="current-password"
                  required
                  value={oldPassword}
                  onChange={(e) => setOldPassword(e.currentTarget.value)}
                />
                <PasswordInput
                  label="New Password"
                  placeholder="Minimum 6 characters"
                  autoComplete="new-password"
                  required
                  value={newPassword}
                  onChange={(e) => setNewPassword(e.currentTarget.value)}
                />
                <PasswordInput
                  label="Confirm New Password"
                  autoComplete="new-password"
                  required
                  value={confirmPassword}
                  onChange={(e) => setConfirmPassword(e.currentTarget.value)}
                />
                <Group justify="flex-end">
                  <Button type="submit" loading={savingPassword}>
                    Change Password
                  </Button>
                </Group>
              </Stack>
            </form>
          )}
        </Stack>
      </Paper>
    </Stack>
  );
}
