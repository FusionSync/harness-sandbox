import { createContext, useCallback, useContext, useEffect, useState, type ReactNode } from 'react';
import { api, getStoredToken, setStoredToken, setUnauthorizedHandler } from './api';
import type { AuthTokenResponse, UserView } from './types';

interface AuthContextValue {
  loading: boolean;
  initialized: boolean | null;
  user: UserView | null;
  refreshSession: () => Promise<void>;
  applyAuthResponse: (resp: AuthTokenResponse) => void;
  updateCurrentUser: (user: UserView) => void;
  signOut: () => void;
}

const AuthContext = createContext<AuthContextValue | null>(null);

export function AuthProvider({ children }: { children: ReactNode }) {
  const [loading, setLoading] = useState(true);
  const [initialized, setInitialized] = useState<boolean | null>(null);
  const [user, setUser] = useState<UserView | null>(null);

  const signOut = useCallback(() => {
    setStoredToken(null);
    setUser(null);
  }, []);

  const refreshSession = useCallback(async () => {
    setLoading(true);
    try {
      const status = await api.getSetupStatus();
      setInitialized(status.initialized);
      if (!status.initialized) {
        setStoredToken(null);
        setUser(null);
        return;
      }
      const token = getStoredToken();
      if (!token) {
        setUser(null);
        return;
      }
      try {
        const me = await api.getMe();
        setUser(me);
      } catch {
        setStoredToken(null);
        setUser(null);
      }
    } catch {
      setInitialized(true);
      setUser(null);
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    setUnauthorizedHandler(signOut);
    void refreshSession();
    return () => setUnauthorizedHandler(null);
  }, [refreshSession, signOut]);

  const applyAuthResponse = useCallback((resp: AuthTokenResponse) => {
    setStoredToken(resp.token);
    setInitialized(true);
    setUser(resp.user);
  }, []);

  const updateCurrentUser = useCallback((next: UserView) => {
    setUser(next);
  }, []);

  return (
    <AuthContext.Provider
      value={{
        loading,
        initialized,
        user,
        refreshSession,
        applyAuthResponse,
        updateCurrentUser,
        signOut,
      }}
    >
      {children}
    </AuthContext.Provider>
  );
}

export function useAuth(): AuthContextValue {
  const ctx = useContext(AuthContext);
  if (!ctx) {
    throw new Error('useAuth must be used inside AuthProvider');
  }
  return ctx;
}
