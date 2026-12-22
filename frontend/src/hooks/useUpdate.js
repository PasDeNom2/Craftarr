import { create } from 'zustand';
import { useQuery } from '@tanstack/react-query';
import { useAuthStore } from '../store';
import { getUpdateStatus } from '../services/features/update';

export const UPDATE_KEY = ['craftarr-update'];

/** Fenêtre de mise à jour : ouverte depuis la barre latérale ou les Paramètres. */
export const useUpdateDialog = create((set) => ({
  open: false,
  show: () => set({ open: true }),
  hide: () => set({ open: false }),
}));

/**
 * Version de Craftarr et mise à jour en cours (administrateurs). Pendant une mise à jour, l'API
 * disparaît quelques secondes : la dernière réponse reste affichée et l'interrogation continue.
 */
export function useUpdateStatus() {
  const isAdmin = useAuthStore(s => s.user?.role === 'admin');
  return useQuery({
    queryKey: UPDATE_KEY,
    queryFn: getUpdateStatus,
    enabled: isAdmin,
    retry: false,
    staleTime: 60_000,
    refetchInterval: q => (q.state.data?.job?.state === 'running' ? 2000 : 30 * 60_000),
  });
}
