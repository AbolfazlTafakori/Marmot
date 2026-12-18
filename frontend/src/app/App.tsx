import { PeersPage } from '@/features/peers/PeersPage';
import type { ReactElement } from 'react';
import { BrowserRouter, Navigate, Route, Routes } from 'react-router-dom';
import { LoginPage } from '@/features/auth/LoginPage';
import { SecurityOnboardingPage } from '@/features/auth/SecurityOnboardingPage';
import { DashboardPage } from '@/features/dashboard/DashboardPage';
import { DoctorPage } from '@/features/doctor/DoctorPage';
import { PortsPage } from '@/features/ports/PortsPage';
import { SystemPage } from '@/features/system/SystemPage';
import { TunnelsPage } from '@/features/tunnels/TunnelsPage';
import { getPanelBasePath } from '@/shared/api/client';
import { useAuth, type Role } from '@/shared/auth/context';
import { Loading } from '@/shared/ui';
import { Layout } from './Layout';

function Gate({ min, children }: { min: Role; children: ReactElement }) {
  const { can } = useAuth();
  return can(min) ? children : <Navigate to="/" replace />;
}

export function App() {
  const { me, loading } = useAuth();
  if (loading) {
    return (
      <div className="grid min-h-dvh place-items-center bg-[#09090B] text-zinc-100">
        <Loading />
      </div>
    );
  }
  if (!me) return <LoginPage />;
  if (me.mustChangePassword || me.totpSetupRequired) {
    return <SecurityOnboardingPage />;
  }
  return (
    <BrowserRouter basename={getPanelBasePath() || undefined}>
      <Routes>
        <Route element={<Layout />}>
          <Route index element={<DashboardPage />} />
          <Route path="tunnels" element={<TunnelsPage />} />
          <Route path="peers" element={<PeersPage />} />
          <Route
            path="lab"
            element={
              <Gate min="operator">
                <DoctorPage />
              </Gate>
            }
          />
          <Route
            path="doctor"
            element={
              <Gate min="operator">
                <DoctorPage />
              </Gate>
            }
          />
          <Route path="routing" element={<PortsPage />} />
          <Route path="ports" element={<PortsPage />} />
          <Route path="system" element={<SystemPage />} />
          <Route path="config" element={<SystemPage initialTab="config" />} />
          <Route path="settings" element={<SystemPage initialTab="security" />} />
          <Route
            path="admins"
            element={
              <Gate min="owner">
                <SystemPage initialTab="admins" />
              </Gate>
            }
          />
          <Route
            path="audit"
            element={
              <Gate min="operator">
                <SystemPage initialTab="audit" />
              </Gate>
            }
          />
          <Route path="*" element={<Navigate to="/" replace />} />
        </Route>
      </Routes>
    </BrowserRouter>
  );
}
