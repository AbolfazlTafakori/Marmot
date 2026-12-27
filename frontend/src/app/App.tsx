import { BrowserRouter, HashRouter } from 'react-router-dom';
import { LoginPage } from '@/features/auth/LoginPage';
import { SecurityOnboardingPage } from '@/features/auth/SecurityOnboardingPage';
import { getPanelBasePath } from '@/shared/api/client';
import { useAuth } from '@/shared/auth/context';
import { Console } from '@/console/Console';
import { Sky } from '@/console/Phoenix';
import { Skeleton } from '@/console/kit';
export function App() {
  const { me, loading } = useAuth();
  const Router = import.meta.env.MODE === 'demo' ? HashRouter : BrowserRouter;
  return (
    <>
      <Sky />
      {loading ? (
        <div className="pad">
          <Skeleton />
        </div>
      ) : !me ? (
        <div className="legacy">
          <LoginPage />
        </div>
      ) : me.mustChangePassword || me.totpSetupRequired ? (
        <div className="legacy">
          <SecurityOnboardingPage />
        </div>
      ) : (
        <Router basename={getPanelBasePath() || undefined}>
          <Console />
        </Router>
      )}
    </>
  );
}
