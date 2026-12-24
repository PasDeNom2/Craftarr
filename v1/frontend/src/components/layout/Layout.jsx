import React, { useEffect, useRef } from 'react';
import { Outlet, useLocation } from 'react-router-dom';
import Sidebar from './Sidebar';
import { useServerStore } from '../../store';
import { getServers } from '../../services/api';
import { flushUploads, clearUploads } from '../../services/pendingUploads';
import { getSocket } from '../../hooks/useSocket';
import { useQueryClient } from '@tanstack/react-query';
import { useI18n } from '../../i18n';
import toast from 'react-hot-toast';
import ErrorBoundary from '../ui/ErrorBoundary';
import ConnectionBanner from '../ui/ConnectionBanner';
import UpdateDialog from '../update/UpdateDialog';
import { isInstalling } from '../../utils/server';

export default function Layout() {
  const { setServers, updateServer, addServer } = useServerStore();
  const installing = useServerStore(s => s.servers.some(isInstalling));
  const qc = useQueryClient();
  const location = useLocation();
  const { t } = useI18n();
  const tRef = useRef(t);
  tRef.current = t;

  // Pourcentage d'installation sur le tableau de bord : le détail en direct ne va qu'à la page du serveur
  useEffect(() => {
    if (!installing) return undefined;
    const timer = setInterval(() => getServers().then(setServers).catch(() => {}), 3000);
    return () => clearInterval(timer);
  }, [installing, setServers]);

  useEffect(() => {
    // En cas d'erreur réseau, la liste affichée est conservée
    function refreshServers() {
      getServers().then(setServers).catch(console.error);
    }

    refreshServers();

    const socket = getSocket();

    // Re-fetch la liste des serveurs à chaque reconnexion (rebuild backend, perte réseau…)
    const onConnect = () => refreshServers();
    socket.on('connect', onConnect);

    socket.on('server:update-available', ({ serverName, latestVersion }) => {
      toast(tRef.current('toast.updateAvailable', { name: serverName, version: latestVersion }), { duration: 8000 });
    });

    const applyStatus = (serverId, status, extra = {}) => {
      updateServer(serverId, { status, ...extra });
      qc.setQueryData(['server', serverId], old => old ? { ...old, status, ...extra } : old);
    };

    // Le backend envoie le vrai statut (« starting » : Minecraft démarre encore)
    const onInstallDone = ({ serverId, status }) => {
      applyStatus(serverId, status || 'starting', { install: null, install_error: null });
      qc.invalidateQueries({ queryKey: ['server', serverId] });
      flushUploads(serverId, tRef.current);
    };
    const onInstallError = ({ serverId, message, failures }) => {
      applyStatus(serverId, 'error', { install: null, install_error: { kind: 'install', message, failures: failures || [] } });
      const pending = clearUploads(serverId);
      if (pending && (pending.icon || pending.world)) {
        toast.error(tRef.current('deploy.pendingUploadsAborted'));
      }
    };
    const onUpdateDone     = ({ serverId, version, status }) => {
      applyStatus(serverId, status || 'starting', { modpack_version: version, install: null });
      qc.invalidateQueries({ queryKey: ['server', serverId] });
    };
    const onUpdateError    = ({ serverId, serverName, error }) => {
      toast.error(tRef.current('srvInstall.updateFailedToast', { name: serverName, error }), { duration: 10000 });
      qc.invalidateQueries({ queryKey: ['server', serverId] });
    };
    const onServerStatus   = ({ serverId, status }) => applyStatus(serverId, status, isInstalling({ status }) ? {} : { install: null });
    // Avancement de l'installation : gardé avec le serveur, donc visible dans tous ses onglets
    const patchInstall = (serverId, change) => {
      const next = old => ({ ...old, install: change(old.install) });
      const known = useServerStore.getState().servers.find(s => s.id === serverId);
      if (known) updateServer(serverId, next(known));
      qc.setQueryData(['server', serverId], old => old ? next(old) : old);
    };
    const onProgress = ({ serverId, ...install }) => patchInstall(serverId, () => ({ ...install, question: null }));
    const onQuestion = ({ serverId, ...question }) => patchInstall(serverId, install => ({ ...install, question }));
    const onPregen = ({ serverId, status, progress, eta, message, worldIndex }) => {
      const patch = { pregen_status: status, pregen_progress: progress, pregen_eta: eta, pregen_message: message, pregen_world_index: worldIndex ?? 0 };
      updateServer(serverId, patch);
      qc.setQueryData(['server', serverId], old => old ? { ...old, ...patch } : old);
    };
    const onServerCreated  = (server) => {
      // Ajout immédiat si pas déjà dans le store (ex: créé depuis un autre client)
      const { servers } = useServerStore.getState();
      if (!servers.find(s => s.id === server.id)) addServer(server);
    };

    socket.on('install:done',       onInstallDone);
    socket.on('install:error',      onInstallError);
    socket.on('server:update-done', onUpdateDone);
    socket.on('server:update-error', onUpdateError);
    socket.on('install:progress',   onProgress);
    socket.on('install:no-server-pack', onQuestion);
    socket.on('server:status',      onServerStatus);
    socket.on('server:created',     onServerCreated);
    socket.on('pregen:update',      onPregen);

    return () => {
      socket.off('connect',           onConnect);
      socket.off('install:done',      onInstallDone);
      socket.off('install:error',     onInstallError);
      socket.off('server:update-done', onUpdateDone);
      socket.off('server:update-error', onUpdateError);
      socket.off('install:progress',  onProgress);
      socket.off('install:no-server-pack', onQuestion);
      socket.off('server:status',     onServerStatus);
      socket.off('server:created',    onServerCreated);
      socket.off('pregen:update',     onPregen);
      socket.off('server:update-available');
    };
  }, [setServers, updateServer, addServer, qc]);

  return (
    <div className="flex h-screen h-dvh overflow-hidden bg-bg">
      <Sidebar />
      <div className="flex-1 flex flex-col overflow-hidden min-w-0">
        <ConnectionBanner />
        <main className="flex-1 overflow-y-auto">
          {/* Une page qui plante n'emporte pas la navigation ; changer de page efface l'erreur */}
          <ErrorBoundary scope="panel" resetKey={location.pathname}>
            <div key={location.pathname} className="page-in h-full">
              <Outlet />
            </div>
          </ErrorBoundary>
        </main>
      </div>
      <UpdateDialog />
    </div>
  );
}
