import { Outlet, useLocation, useNavigate } from 'react-router-dom';
import {
  AppShell,
  Avatar,
  Box,
  Divider,
  Group,
  Menu,
  NavLink,
  Stack,
  Text,
  UnstyledButton,
} from '@mantine/core';
import {
  Activity,
  BookOpen,
  Box as BoxIcon,
  Check,
  ChevronsUpDown,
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
import { getCurrentLocale, type SupportedLocale } from '../i18n';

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

function getInitials(name: string): string {
  const parts = name.trim().split(/\s+/).filter(Boolean);
  if (parts.length === 0) return 'U';
  if (parts.length === 1) {
    return parts[0].slice(0, 2).toUpperCase();
  }
  return `${parts[0][0]}${parts[parts.length - 1][0]}`.toUpperCase();
}

export function ConsoleLayout() {
  const { t, i18n } = useTranslation();
  const { user, signOut } = useAuth();
  const location = useLocation();
  const navigate = useNavigate();

  const isAdmin = user?.platformRole === 'admin';
  const currentLocale = getCurrentLocale();
  const zhName = i18n.getFixedT('zh-CN')('language.zhName');

  const displayName =
    user?.displayName || user?.username || user?.authSubject || t('common.userFallback');
  const handle = user?.username || user?.authSubject || '';
  const roleLabel = user?.platformRole ? t(`roles.${user.platformRole}`) : '';
  const formattedRole =
    roleLabel.length > 0 ? roleLabel[0].toUpperCase() + roleLabel.slice(1) : '';
  const secondaryLine = [handle, formattedRole].filter(Boolean).join(' · ');

  const isPathActive = (path: string) =>
    location.pathname === path || location.pathname.startsWith(`${path}/`);

  const handleSignOut = () => {
    signOut();
    navigate('/login', { replace: true });
  };

  const handleLocaleChange = (next: SupportedLocale) => {
    void i18n.changeLanguage(next);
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
          <Menu position="top-start" width={200} shadow="md" withArrow={false}>
            <Menu.Target>
              <UnstyledButton className="console-user-trigger">
                <Group gap="xs" wrap="nowrap" justify="space-between">
                  <Group gap="xs" wrap="nowrap" style={{ minWidth: 0, flex: 1 }}>
                    <Avatar
                      size={28}
                      radius="sm"
                      color="slate"
                      styles={{
                        placeholder: {
                          backgroundColor: '#e2e8f0',
                          color: '#334155',
                          fontSize: 11,
                          fontWeight: 600,
                        },
                      }}
                    >
                      {getInitials(displayName)}
                    </Avatar>
                    <Box style={{ minWidth: 0, flex: 1 }}>
                      <Text fz="xs" fw={600} c="#0f172a" lh={1.3} truncate>
                        {displayName}
                      </Text>
                      <Text fz={11} c="#64748b" lh={1.3} truncate>
                        {secondaryLine}
                      </Text>
                    </Box>
                  </Group>
                  <ChevronsUpDown size={14} color="#94a3b8" style={{ flexShrink: 0 }} />
                </Group>
              </UnstyledButton>
            </Menu.Target>

            <Menu.Dropdown>
              <Menu.Item
                leftSection={<UserIcon size={14} />}
                onClick={() => navigate('/account')}
              >
                {t('nav.account')}
              </Menu.Item>

              <Menu.Divider />

              <Menu.Label>{t('language.label')}</Menu.Label>
              <Menu.Item
                rightSection={currentLocale === 'en' ? <Check size={14} /> : null}
                onClick={() => handleLocaleChange('en')}
              >
                English
              </Menu.Item>
              <Menu.Item
                rightSection={currentLocale === 'zh-CN' ? <Check size={14} /> : null}
                onClick={() => handleLocaleChange('zh-CN')}
              >
                {zhName}
              </Menu.Item>

              <Menu.Divider />

              <Menu.Item
                color="red"
                leftSection={<LogOut size={14} />}
                onClick={handleSignOut}
              >
                {t('nav.signOut')}
              </Menu.Item>
            </Menu.Dropdown>
          </Menu>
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
