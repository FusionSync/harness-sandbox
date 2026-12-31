import { Navigate, Route, Routes } from 'react-router-dom';
import { Center, Loader } from '@mantine/core';
import { useAuth } from './auth';
import { ConsoleLayout } from './components/ConsoleLayout';
import { AccountPage } from './pages/AccountPage';
import { InstancesPage } from './pages/InstancesPage';
import { LoginPage } from './pages/LoginPage';
import { NetworkPage } from './pages/NetworkPage';
import { NodesPage } from './pages/NodesPage';
import { PoliciesPage } from './pages/PoliciesPage';
import { SetupPage } from './pages/SetupPage';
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
        <Route path="/instances" element={<InstancesPage />} />
        {isAdmin ? (
          <>
            <Route path="/network" element={<NetworkPage />} />
            <Route path="/policies" element={<PoliciesPage />} />
            <Route path="/users" element={<UsersPage />} />
          </>
        ) : (
          <Route path="/account" element={<AccountPage />} />
        )}
        <Route path="*" element={<Navigate to="/nodes" replace />} />
      </Route>
    </Routes>
  );
}
