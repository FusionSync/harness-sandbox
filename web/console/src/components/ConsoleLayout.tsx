import { Outlet, useLocation, useNavigate } from 'react-router-dom';
import { AppShell, Badge, Box, Button, Divider, Group, NavLink, Stack, Text } from '@mantine/core';
import {
  Activity,
  BookOpen,
  Box as BoxIcon,
  Cpu,
  GitBranch,
  HardDrive,
  LogOut,
  Network,
  Radio,
  Server,
  Shield,
  ShieldCheck,
  Terminal,
  User as UserIcon,
  Users,
} from 'lucide-react';
import { useAuth } from '../auth';

interface NavChild {
  label: string;
  path: string;
  icon: typeof Server;
}

interface NavGroup {
  label: string;
  icon: typeof Server;
  children: NavChild[];
}

const ADMIN_GROUPS: NavGroup[] = [
  {
    label: 'Mesh',
    icon: Network,
    children: [
      { label: 'Nodes', path: '/nodes', icon: Server },
      { label: 'Connections', path: '/mesh/connections', icon: Activity },
      { label: 'Topology', path: '/mesh/topology', icon: GitBranch },
      { label: 'Relays', path: '/mesh/relays', icon: Radio },
    ],
  },
  {
    label: 'Compute',
    icon: Cpu,
    children: [
      { label: 'Instances', path: '/compute/instances', icon: BoxIcon },
      { label: 'Hosts', path: '/compute/hosts', icon: HardDrive },
    ],
  },
  {
    label: 'Access',
    icon: Shield,
    children: [
      { label: 'Policy Rules', path: '/access/policies', icon: ShieldCheck },
      { label: 'Capabilities', path: '/access/capabilities', icon: BookOpen },
    ],
  },
];

const MEMBER_NAV: NavChild[] = [
  { label: 'My Nodes', path: '/nodes', icon: Server },
  { label: 'My Instances', path: '/compute/instances', icon: BoxIcon },
  { label: 'Account', path: '/account', icon: UserIcon },
];

export function ConsoleLayout() {
  const { user, signOut } = useAuth();
  const location = useLocation();
  const navigate = useNavigate();

  const isAdmin = user?.platformRole === 'admin';

  const isPathActive = (path: string) =>
    location.pathname === path || location.pathname.startsWith(`${path}/`);

  const handleSignOut = () => {
    signOut();
    navigate('/login', { replace: true });
  };

  const leafStyles = (active: boolean) => ({
    root: {
      borderRadius: 6,
      padding: '6px 10px',
      fontWeight: active ? 600 : 500,
      fontSize: 13,
      color: active ? '#0f172a' : '#475569',
      backgroundColor: active ? '#e2e8f0' : 'transparent',
    },
  });

  return (
    <AppShell
      navbar={{ width: 232, breakpoint: 'xs' }}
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

        <AppShell.Section grow style={{ overflowY: 'auto' }}>
          {isAdmin ? (
            <Stack gap={4}>
              {ADMIN_GROUPS.map((group) => {
                const GroupIcon = group.icon;
                return (
                  <NavLink
                    key={group.label}
                    label={group.label}
                    leftSection={<GroupIcon size={14} strokeWidth={1.8} color="#64748b" />}
                    defaultOpened
                    childrenOffset={16}
                    styles={{
                      root: {
                        borderRadius: 6,
                        padding: '6px 10px',
                        fontWeight: 600,
                        fontSize: 12,
                        color: '#334155',
                      },
                      children: {
                        paddingTop: 2,
                        paddingBottom: 4,
                      },
                    }}
                  >
                    <Stack gap={2}>
                      {group.children.map((child) => {
                        const ChildIcon = child.icon;
                        const active = isPathActive(child.path);
                        return (
                          <NavLink
                            key={child.path}
                            label={child.label}
                            leftSection={<ChildIcon size={14} strokeWidth={1.8} />}
                            active={active}
                            onClick={() => navigate(child.path)}
                            styles={leafStyles(active)}
                          />
                        );
                      })}
                    </Stack>
                  </NavLink>
                );
              })}

              <Divider my={4} color="#e2e8f0" />

              <NavLink
                label="Users"
                leftSection={<Users size={15} strokeWidth={1.8} />}
                active={isPathActive('/users')}
                onClick={() => navigate('/users')}
                styles={leafStyles(isPathActive('/users'))}
              />
            </Stack>
          ) : (
            <Stack gap={2}>
              {MEMBER_NAV.map((item) => {
                const Icon = item.icon;
                const active = isPathActive(item.path);
                return (
                  <NavLink
                    key={item.path}
                    label={item.label}
                    leftSection={<Icon size={15} strokeWidth={1.8} />}
                    active={active}
                    onClick={() => navigate(item.path)}
                    styles={leafStyles(active)}
                  />
                );
              })}
            </Stack>
          )}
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
