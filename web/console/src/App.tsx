import { Navigate, Route, Routes } from 'react-router-dom';
import { Center, Loader } from '@mantine/core';
import { useAuth } from './auth';
import { ConsoleLayout } from './components/ConsoleLayout';
import { AccountPage } from './pages/AccountPage';
import { CapabilitiesPage } from './pages/CapabilitiesPage';
import { ConnectionsPage } from './pages/ConnectionsPage';
import { HostsPage } from './pages/HostsPage';
import { InstancesPage } from './pages/InstancesPage';
import { LoginPage } from './pages/LoginPage';
import { NodesPage } from './pages/NodesPage';
import { PoliciesPage } from './pages/PoliciesPage';
import { RelaysPage } from './pages/RelaysPage';
import { SetupPage } from './pages/SetupPage';
import { TopologyPage } from './pages/TopologyPage';
import { UsersPage } from './pages/UsersPage';

export function App() {
  const { loading, initialized, user } = useAuth();

  if (loading) {
    return (
      <Center mih="100vh" bg="#ffffff">
        <Loader size="sm" />
      </Center>
    );
  }

  if (initialized === false) {
    return (
      <Routes>
        <Route path="/setup" element={<SetupPage />} />
        <Route path="*" element={<Navigate to="/setup" replace />} />
      </Routes>
    );
  }

  if (!user) {
    return (
      <Routes>
        <Route path="/login" element={<LoginPage />} />
        <Route path="*" element={<Navigate to="/login" replace />} />
      </Routes>
    );
  }

  const isAdmin = user.platformRole === 'admin';

  return (
    <Routes>
      <Route element={<ConsoleLayout />}>
        <Route path="/nodes" element={<NodesPage />} />
        <Route path="/compute/instances" element={<InstancesPage />} />
        <Route path="/instances" element={<Navigate to="/compute/instances" replace />} />
        {isAdmin ? (
          <>
            <Route path="/mesh/connections" element={<ConnectionsPage />} />
            <Route path="/mesh/topology" element={<TopologyPage />} />
            <Route path="/mesh/relays" element={<RelaysPage />} />
            <Route path="/compute/hosts" element={<HostsPage />} />
            <Route path="/access/policies" element={<PoliciesPage />} />
            <Route path="/access/capabilities" element={<CapabilitiesPage />} />
            <Route path="/users" element={<UsersPage />} />
            <Route path="/network" element={<Navigate to="/mesh/connections" replace />} />
            <Route path="/policies" element={<Navigate to="/access/policies" replace />} />
          </>
        ) : (
          <Route path="/account" element={<AccountPage />} />
        )}
        <Route path="*" element={<Navigate to="/nodes" replace />} />
      </Route>
    </Routes>
  );
}
