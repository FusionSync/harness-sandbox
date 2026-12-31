import { Outlet, useLocation, useNavigate } from 'react-router-dom';
import { AppShell, Badge, Box, Button, Divider, Group, NavLink, Stack, Text } from '@mantine/core';
import {
  Box as BoxIcon,
  LogOut,
  Network,
  Server,
  Shield,
  Terminal,
  User as UserIcon,
  Users,
} from 'lucide-react';
import { useAuth } from '../auth';

interface NavItem {
  label: string;
  path: string;
  icon: typeof Server;
}

const ADMIN_NAV: NavItem[] = [
  { label: 'Nodes', path: '/nodes', icon: Server },
  { label: 'Network', path: '/network', icon: Network },
  { label: 'Instances', path: '/instances', icon: BoxIcon },
  { label: 'Access Policies', path: '/policies', icon: Shield },
  { label: 'Users', path: '/users', icon: Users },
];

const MEMBER_NAV: NavItem[] = [
  { label: 'My Nodes', path: '/nodes', icon: Server },
  { label: 'My Instances', path: '/instances', icon: BoxIcon },
  { label: 'Account', path: '/account', icon: UserIcon },
];

export function ConsoleLayout() {
  const { user, signOut } = useAuth();
  const location = useLocation();
  const navigate = useNavigate();

  const isAdmin = user?.platformRole === 'admin';
  const navItems = isAdmin ? ADMIN_NAV : MEMBER_NAV;

  const handleSignOut = () => {
    signOut();
    navigate('/login', { replace: true });
  };

  return (
    <AppShell
      navbar={{ width: 220, breakpoint: 'xs' }}
      padding="lg"
      styles={{
        main: {
          backgroundColor: '#ffffff',
          minHeight: '100vh',
        },
        navbar: {
          backgroundColor: '#f8fafc',
          borderRight: '1px solid #e2e8f0',
        },
      }}
    >
      <AppShell.Navbar p="sm">
        <AppShell.Section>
          <Group gap="xs" px="xs" py={6}>
            <Box
              w={24}
              h={24}
              style={{
                borderRadius: 5,
                backgroundColor: '#0f172a',
                color: '#ffffff',
                display: 'flex',
                alignItems: 'center',
                justifyContent: 'center',
              }}
            >
              <Terminal size={13} />
            </Box>
            <Text fw={600} size="sm" c="#0f172a" style={{ letterSpacing: '-0.01em' }}>
              Harness Control
            </Text>
          </Group>
          <Divider my="xs" color="#e2e8f0" />
        </AppShell.Section>

        <AppShell.Section grow>
          <Stack gap={2}>
            {navItems.map((item) => {
              const Icon = item.icon;
              const active =
                location.pathname === item.path || location.pathname.startsWith(`${item.path}/`);
              return (
                <NavLink
                  key={item.path}
                  label={item.label}
                  leftSection={<Icon size={15} strokeWidth={1.8} />}
                  active={active}
                  onClick={() => navigate(item.path)}
                  styles={{
                    root: {
                      borderRadius: 6,
                      padding: '7px 10px',
                      fontWeight: active ? 600 : 500,
                      fontSize: 13,
                      color: active ? '#0f172a' : '#475569',
                      backgroundColor: active ? '#e2e8f0' : 'transparent',
                    },
                  }}
                />
              );
            })}
          </Stack>
        </AppShell.Section>

        <AppShell.Section>
          <Divider my="xs" color="#e2e8f0" />
          <Stack gap={6} px="xs" pb={4}>
            <Group justify="space-between" align="center" wrap="nowrap" gap="xs">
              <Box style={{ minWidth: 0 }}>
                <Text size="xs" fw={600} c="#0f172a" truncate>
                  {user?.displayName || user?.username || user?.authSubject || 'User'}
                </Text>
                <Text size="11px" c="#64748b" truncate>
                  {user?.username || user?.authSubject}
                </Text>
              </Box>
              <Badge
                size="xs"
                variant="light"
                color={isAdmin ? 'dark' : 'gray'}
                style={{ flexShrink: 0 }}
              >
                {user?.platformRole}
              </Badge>
            </Group>
            <Button
              variant="subtle"
              color="gray"
              size="xs"
              justify="flex-start"
              leftSection={<LogOut size={13} />}
              onClick={handleSignOut}
              px={6}
            >
              Sign Out
            </Button>
          </Stack>
        </AppShell.Section>
      </AppShell.Navbar>

      <AppShell.Main>
        <Box maw={1320} mx="auto">
          <Outlet />
        </Box>
      </AppShell.Main>
    </AppShell>
  );
}
