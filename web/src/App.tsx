import React from 'react';
import { AppProvider, useApp } from '@/context/AppContext';
import { AuthScreen } from '@/components/AuthScreen';
import { AppShell } from '@/components/AppShell';
import { ToastContainer } from '@/components/ToastContainer';
import { DashboardPage } from '@/pages/DashboardPage';
import { TimelinePage } from '@/pages/TimelinePage';
import { KanbanPage } from '@/pages/KanbanPage';
import { ActivityPage } from '@/pages/ActivityPage';
import { ArchivePage } from '@/pages/ArchivePage';
import { KnowledgeBasePage } from '@/pages/KnowledgeBasePage';
import { SettingsPage } from '@/pages/SettingsPage';

const ActiveView: React.FC = () => {
  const { auth, activePage } = useApp();

  if (!auth) {
    return <AuthScreen />;
  }

  return (
    <AppShell>
      {activePage === 'dashboard' && <DashboardPage />}
      {activePage === 'timeline' && <TimelinePage />}
      {activePage === 'kanban' && <KanbanPage />}
      {activePage === 'activity' && <ActivityPage />}
      {activePage === 'archive' && <ArchivePage />}
      {activePage === 'kb' && <KnowledgeBasePage />}
      {activePage === 'settings' && <SettingsPage />}
    </AppShell>
  );
};

export const App: React.FC = () => {
  return (
    <AppProvider>
      <ActiveView />
      <ToastContainer />
    </AppProvider>
  );
};

export default App;
