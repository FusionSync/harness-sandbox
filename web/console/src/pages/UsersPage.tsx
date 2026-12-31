import { useCallback, useEffect, useMemo, useState } from 'react';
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
  PasswordInput,
  Select,
  Stack,
  Table,
  Text,
  TextInput,
  Title,
  Tooltip,
} from '@mantine/core';
import { notifications } from '@mantine/notifications';
import { AlertCircle, KeyRound, Pencil, Plus, RefreshCw, Search } from 'lucide-react';
import { api } from '../api';
import type { PlatformRole, UserStatus, UserView } from '../types';
import { formatDateTime, getErrorMessage } from '../utils/format';

export function UsersPage() {
  const [loading, setLoading] = useState(true);
  const [users, setUsers] = useState<UserView[]>([]);
  const [search, setSearch] = useState('');
  const [statusFilter, setStatusFilter] = useState<string>('all');
  const [providerFilter, setProviderFilter] = useState<string>('all');

  // Create local user modal
  const [createOpen, setCreateOpen] = useState(false);
  const [newUsername, setNewUsername] = useState('');
  const [newDisplayName, setNewDisplayName] = useState('');
  const [newPassword, setNewPassword] = useState('');
  const [newRole, setNewRole] = useState<PlatformRole>('member');
  const [createError, setCreateError] = useState<string | null>(null);
  const [creating, setCreating] = useState(false);

  // Edit user modal
  const [editingUser, setEditingUser] = useState<UserView | null>(null);
  const [editDisplayName, setEditDisplayName] = useState('');
  const [editRole, setEditRole] = useState<PlatformRole>('member');
  const [editStatus, setEditStatus] = useState<UserStatus>('active');
  const [editError, setEditError] = useState<string | null>(null);
  const [savingEdit, setSavingEdit] = useState(false);

  // Reset password modal
  const [resetTarget, setResetTarget] = useState<UserView | null>(null);
  const [resetPassword, setResetPassword] = useState('');
  const [resetError, setResetError] = useState<string | null>(null);
  const [resetting, setResetting] = useState(false);

  const loadUsers = useCallback(async () => {
    setLoading(true);
    try {
      const list = await api.listUsers({
        status: statusFilter === 'all' ? undefined : statusFilter,
      });
      setUsers(list);
    } catch (err) {
      notifications.show({
        title: 'Failed to load users',
        message: getErrorMessage(err),
        color: 'red',
      });
    } finally {
      setLoading(false);
    }
  }, [statusFilter]);

  useEffect(() => {
    void loadUsers();
  }, [loadUsers]);

  const filteredUsers = useMemo(() => {
    const q = search.trim().toLowerCase();
    return users.filter((u) => {
      if (providerFilter === 'local' && u.authProvider !== 'local') return false;
      if (providerFilter === 'external' && u.authProvider === 'local') return false;
      if (!q) return true;
      return (
        u.displayName.toLowerCase().includes(q) ||
        (u.username ?? '').toLowerCase().includes(q) ||
        u.authSubject.toLowerCase().includes(q) ||
        u.authProvider.toLowerCase().includes(q)
      );
    });
  }, [users, search, providerFilter]);

  const openCreateModal = () => {
    setNewUsername('');
    setNewDisplayName('');
    setNewPassword('');
    setNewRole('member');
    setCreateError(null);
    setCreateOpen(true);
  };

  const handleCreateUser = async (e: React.FormEvent) => {
    e.preventDefault();
    setCreateError(null);
    if (newUsername.trim().length < 2) {
      setCreateError('Username must be at least 2 characters.');
      return;
    }
    if (newPassword.length < 6) {
      setCreateError('Password must be at least 6 characters.');
      return;
    }
    setCreating(true);
    try {
      const created = await api.createUser({
        username: newUsername.trim(),
        password: newPassword,
        displayName: newDisplayName.trim() || newUsername.trim(),
        platformRole: newRole,
      });
      setCreateOpen(false);
      notifications.show({
        title: 'Local user created',
        message: `Created ${created.username ?? created.displayName}.`,
        color: 'teal',
      });
      await loadUsers();
    } catch (err) {
      setCreateError(getErrorMessage(err));
    } finally {
      setCreating(false);
    }
  };

  const openEditModal = (u: UserView) => {
    setEditingUser(u);
    setEditDisplayName(u.displayName);
    setEditRole(u.platformRole);
    setEditStatus(u.status);
    setEditError(null);
  };

  const handleSaveEdit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!editingUser) return;
    setEditError(null);
    setSavingEdit(true);
    try {
      await api.updateUser(editingUser.id, {
        displayName: editDisplayName.trim(),
        platformRole: editRole,
        status: editStatus,
      });
      setEditingUser(null);
      notifications.show({
        title: 'User updated',
        message: `Updated ${editDisplayName.trim() || editingUser.authSubject}.`,
        color: 'teal',
      });
      await loadUsers();
    } catch (err) {
      setEditError(getErrorMessage(err));
    } finally {
      setSavingEdit(false);
    }
  };

  const openResetModal = (u: UserView) => {
    setResetTarget(u);
    setResetPassword('');
    setResetError(null);
  };

  const handleResetPassword = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!resetTarget) return;
    setResetError(null);
    if (resetPassword.length < 6) {
      setResetError('New password must be at least 6 characters.');
      return;
    }
    setResetting(true);
    try {
      await api.resetUserPassword(resetTarget.id, resetPassword);
      setResetTarget(null);
      notifications.show({
        title: 'Password reset',
        message: `Updated password for ${resetTarget.username ?? resetTarget.displayName}.`,
        color: 'teal',
      });
    } catch (err) {
      setResetError(getErrorMessage(err));
    } finally {
      setResetting(false);
    }
  };

  return (
    <Stack gap="md">
      <Group justify="space-between" align="center">
        <Title order={3} c="#0f172a">
          Users
        </Title>
        <Group gap="xs">
          <Button
            variant="default"
            leftSection={<RefreshCw size={13} />}
            loading={loading}
            onClick={() => void loadUsers()}
          >
            Refresh
          </Button>
          <Button leftSection={<Plus size={13} />} onClick={openCreateModal}>
            + Create Local User
          </Button>
        </Group>
      </Group>

      <Group gap="sm" wrap="wrap">
        <TextInput
          placeholder="Search display name, username, subject..."
          leftSection={<Search size={14} />}
          size="xs"
          w={300}
          value={search}
          onChange={(e) => setSearch(e.currentTarget.value)}
        />
        <Select
          size="xs"
          w={150}
          value={statusFilter}
          onChange={(v) => v && setStatusFilter(v)}
          data={[
            { value: 'all', label: 'All statuses' },
            { value: 'active', label: 'Active' },
            { value: 'disabled', label: 'Disabled' },
          ]}
        />
        <Select
          size="xs"
          w={150}
          value={providerFilter}
          onChange={(v) => v && setProviderFilter(v)}
          data={[
            { value: 'all', label: 'All providers' },
            { value: 'local', label: 'Local' },
            { value: 'external', label: 'External' },
          ]}
        />
      </Group>

      <Box className="console-table-wrap">
        {loading && users.length === 0 ? (
          <Group justify="center" py="xl">
            <Loader size="sm" />
          </Group>
        ) : filteredUsers.length === 0 ? (
          <Box py="xl" px="md" ta="center">
            <Text size="sm" c="#64748b">
              No users match the current filter.
            </Text>
          </Box>
        ) : (
          <Table>
            <Table.Thead>
              <Table.Tr>
                <Table.Th>Display Name</Table.Th>
                <Table.Th>Username</Table.Th>
                <Table.Th>Auth Provider</Table.Th>
                <Table.Th>Role</Table.Th>
                <Table.Th>Status</Table.Th>
                <Table.Th>Created</Table.Th>
                <Table.Th w={88}>Actions</Table.Th>
              </Table.Tr>
            </Table.Thead>
            <Table.Tbody>
              {filteredUsers.map((u) => {
                const isLocal = u.authProvider === 'local';
                return (
                  <Table.Tr key={u.id}>
                    <Table.Td fw={500}>{u.displayName || '-'}</Table.Td>
                    <Table.Td>
                      {u.username ? (
                        <Code fz="xs">{u.username}</Code>
                      ) : (
                        <Text size="xs" c="#94a3b8">
                          -
                        </Text>
                      )}
                    </Table.Td>
                    <Table.Td>
                      {isLocal ? (
                        <Badge size="xs" variant="outline" color="gray">
                          local
                        </Badge>
                      ) : (
                        <Group gap={6} wrap="nowrap">
                          <Badge size="xs" variant="light" color="blue">
                            {u.authProvider}
                          </Badge>
                          <Code fz="xs">{u.authSubject}</Code>
                        </Group>
                      )}
                    </Table.Td>
                    <Table.Td>
                      <Badge
                        size="xs"
                        variant="light"
                        color={u.platformRole === 'admin' ? 'dark' : 'gray'}
                      >
                        {u.platformRole}
                      </Badge>
                    </Table.Td>
                    <Table.Td>
                      <Group gap={6} wrap="nowrap">
                        <span
                          className="status-dot"
                          style={{
                            backgroundColor: u.status === 'active' ? '#10b981' : '#ef4444',
                          }}
                        />
                        <Text size="xs" c="#334155">
                          {u.status}
                        </Text>
                      </Group>
                    </Table.Td>
                    <Table.Td>
                      <Text size="xs" c="#64748b">
                        {formatDateTime(u.createdAt)}
                      </Text>
                    </Table.Td>
                    <Table.Td>
                      <Group gap={4} wrap="nowrap">
                        <Tooltip label="Edit user">
                          <ActionIcon
                            variant="subtle"
                            color="gray"
                            size="sm"
                            onClick={() => openEditModal(u)}
                          >
                            <Pencil size={13} />
                          </ActionIcon>
                        </Tooltip>
                        {isLocal && (
                          <Tooltip label="Reset local password">
                            <ActionIcon
                              variant="subtle"
                              color="gray"
                              size="sm"
                              onClick={() => openResetModal(u)}
                            >
                              <KeyRound size={13} />
                            </ActionIcon>
                          </Tooltip>
                        )}
                      </Group>
                    </Table.Td>
                  </Table.Tr>
                );
              })}
            </Table.Tbody>
          </Table>
        )}
      </Box>

      <Modal
        opened={createOpen}
        onClose={() => setCreateOpen(false)}
        title="Create Local User"
        size="sm"
      >
        <form onSubmit={handleCreateUser}>
          <Stack gap="sm">
            {createError && (
              <Alert color="red" variant="light" icon={<AlertCircle size={16} />}>
                {createError}
              </Alert>
            )}
            <TextInput
              label="Username"
              placeholder="jdoe"
              required
              value={newUsername}
              onChange={(e) => setNewUsername(e.currentTarget.value)}
            />
            <TextInput
              label="Display Name"
              placeholder="Jane Doe"
              value={newDisplayName}
              onChange={(e) => setNewDisplayName(e.currentTarget.value)}
            />
            <PasswordInput
              label="Initial Password"
              placeholder="Minimum 6 characters"
              required
              value={newPassword}
              onChange={(e) => setNewPassword(e.currentTarget.value)}
            />
            <Select
              label="Platform Role"
              value={newRole}
              onChange={(v) => v && setNewRole(v as PlatformRole)}
              data={[
                { value: 'member', label: 'member' },
                { value: 'admin', label: 'admin' },
              ]}
            />
            <Group justify="flex-end" mt="xs">
              <Button variant="default" onClick={() => setCreateOpen(false)}>
                Cancel
              </Button>
              <Button type="submit" loading={creating}>
                Create User
              </Button>
            </Group>
          </Stack>
        </form>
      </Modal>

      <Modal
        opened={Boolean(editingUser)}
        onClose={() => setEditingUser(null)}
        title={`Edit User — ${editingUser?.displayName || editingUser?.authSubject || ''}`}
        size="sm"
      >
        <form onSubmit={handleSaveEdit}>
          <Stack gap="sm">
            {editError && (
              <Alert color="red" variant="light" icon={<AlertCircle size={16} />}>
                {editError}
              </Alert>
            )}
            <TextInput
              label="Display Name"
              value={editDisplayName}
              onChange={(e) => setEditDisplayName(e.currentTarget.value)}
            />
            <Select
              label="Platform Role"
              value={editRole}
              onChange={(v) => v && setEditRole(v as PlatformRole)}
              data={[
                { value: 'member', label: 'member' },
                { value: 'admin', label: 'admin' },
              ]}
            />
            <Select
              label="Account Status"
              value={editStatus}
              onChange={(v) => v && setEditStatus(v as UserStatus)}
              data={[
                { value: 'active', label: 'active' },
                { value: 'disabled', label: 'disabled' },
              ]}
            />
            <Group justify="flex-end" mt="xs">
              <Button variant="default" onClick={() => setEditingUser(null)}>
                Cancel
              </Button>
              <Button type="submit" loading={savingEdit}>
                Save Changes
              </Button>
            </Group>
          </Stack>
        </form>
      </Modal>

      <Modal
        opened={Boolean(resetTarget)}
        onClose={() => setResetTarget(null)}
        title={`Reset Password — ${resetTarget?.username || resetTarget?.displayName || ''}`}
        size="sm"
      >
        <form onSubmit={handleResetPassword}>
          <Stack gap="sm">
            {resetError && (
              <Alert color="red" variant="light" icon={<AlertCircle size={16} />}>
                {resetError}
              </Alert>
            )}
            <PasswordInput
              label="New Password"
              placeholder="Minimum 6 characters"
              required
              value={resetPassword}
              onChange={(e) => setResetPassword(e.currentTarget.value)}
            />
            <Group justify="flex-end" mt="xs">
              <Button variant="default" onClick={() => setResetTarget(null)}>
                Cancel
              </Button>
              <Button type="submit" loading={resetting}>
                Reset Password
              </Button>
            </Group>
          </Stack>
        </form>
      </Modal>
    </Stack>
  );
}
