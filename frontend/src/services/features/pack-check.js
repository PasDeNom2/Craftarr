import api from '../api';

export const getPackCheck = (id) => api.get(`/servers/${id}/pack-check`).then(r => r.data);
export const startPackCheck = (id) => api.post(`/servers/${id}/pack-check`).then(r => r.data);
export const repairPack = (id, files) => api.post(`/servers/${id}/pack-check/repair`, files ? { files } : {}).then(r => r.data);
export const dismissInstallError = (id) => api.delete(`/servers/${id}/install-error`).then(r => r.data);
