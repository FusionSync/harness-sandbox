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
import { useTranslation } from 'react-i18next';
import { useAuth } from '../auth';
import { LanguageToggle } from './LanguageToggle';

interface NavChild {
  labelKey: string;
  path: string;
  icon: typeof Server;
}

interface NavGroup {
  labelKey: string;
  icon: typeof Server;
  children: NavChild[];
}

const ADMIN_GROUPS: NavGroup[] = [
  {
    labelKey: 'nav.mesh',
    icon: Network,
    children: [
      { labelKey: 'nav.nodes', path: '/nodes', icon: Server },
      { labelKey: 'nav.connections', path: '/mesh/connections', icon: Activity },
      { labelKey: 'nav.topology', path: '/mesh/topology', icon: GitBranch },
      { labelKey: 'nav.relays', path: '/mesh/relays', icon: Radio },
    ],
  },
  {
    labelKey: 'nav.compute',
    icon: Cpu,
    children: [
      { labelKey: 'nav.instances', path: '/compute/instances', icon: BoxIcon },
      { labelKey: 'nav.hosts', path: '/compute/hosts', icon: HardDrive },
    ],
  },
  {
    labelKey: 'nav.access',
    icon: Shield,
    children: [
      { labelKey: 'nav.policyRules', path: '/access/policies', icon: ShieldCheck },
      { labelKey: 'nav.capabilities', path: '/access/capabilities', icon: BookOpen },
    ],
  },
];

const MEMBER_NAV: NavChild[] = [
  { labelKey: 'nav.myNodes', path: '/nodes', icon: Server },
  { labelKey: 'nav.myInstances', path: '/compute/instances', icon: BoxIcon },
  { labelKey: 'nav.account', path: '/account', icon: UserIcon },
];

export function ConsoleLayout() {
  const { t } = useTranslation();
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
              {t('app.name')}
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
                    key={group.labelKey}
                    label={t(group.labelKey)}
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
                            label={t(child.labelKey)}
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
                label={t('nav.users')}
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
                    label={t(item.labelKey)}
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
          <Stack gap={8} px="xs" pb={4}>
            <LanguageToggle fullWidth />
            <Group justify="space-between" align="center" wrap="nowrap" gap="xs">
              <Box style={{ minWidth: 0 }}>
                <Text size="xs" fw={600} c="#0f172a" truncate>
                  {user?.displayName ||
                    user?.username ||
                    user?.authSubject ||
                    t('common.userFallback')}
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
                {user?.platformRole ? t(`roles.${user.platformRole}`) : ''}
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
              {t('nav.signOut')}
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
